package discord

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/messaging"
)

// The bot's parts (forge 26j-3d): the invite URL with the least
// permissions the bot needs, joining (a check that its role may view the
// channel), direct messages, buttons as message components and their
// presses as Gateway interactions, and the bot's own mentions.

// AuthorizeURL is Discord's OAuth2 authorize page, where a server
// administrator adds the bot.
const AuthorizeURL = "https://discord.com/oauth2/authorize"

// Permissions are the bot's: add reactions, view channels, send
// messages, attach files, read message history, create public threads
// and send messages in threads.
const Permissions = 1<<6 | 1<<10 | 1<<11 | 1<<15 | 1<<16 | 1<<35 | 1<<38

// InviteURL is the link adding the application's bot to guild.
func InviteURL(app, guild string) string {
	q := url.Values{"client_id": {app}, "scope": {"bot applications.commands"}, "permissions": {strconv.FormatInt(Permissions, 10)}}
	if guild != "" {
		q.Set("guild_id", guild)
		q.Set("disable_guild_select", "true")
	}
	return AuthorizeURL + "?" + q.Encode()
}

// install is bot.install: the invite link for the connection's server.
func (x *Session) install(ctx adapter.Context) (messaging.Install, error) {
	var app struct {
		ID string `json:"id"`
	}
	if err := x.do(ctx, http.MethodGet, "/applications/@me", nil, &app); err != nil {
		return messaging.Install{}, err
	}
	return messaging.Install{Kind: messaging.InstallLink, URL: InviteURL(app.ID, x.guild),
		Instructions: "As an administrator of the Discord server, open the link and authorize the Axiom bot. " +
			"In the Developer Portal, turn on the Message Content intent so agents hear every message (mentions arrive without it). " +
			"The bot sees the channels its role may view: allow its role in a private channel to bring it there."}, nil
}

// join is channel.join: Discord bots join nothing, they see what their
// role may view, so this checks the bot can read the channel.
func (x *Session) join(ctx adapter.Context, channel string) error {
	if channel == "" {
		return connectors.Errorf(connectors.CodeInvalid, "channel.join needs a channel")
	}
	var c dChannel
	err := x.do(ctx, http.MethodGet, "/channels/"+channel, nil, &c)
	if e := connectors.AsError(err); e != nil && e.Code == connectors.CodeAuth && strings.Contains(e.Message, "(50001)") {
		return connectors.Errorf(connectors.CodeInvalid, "the Axiom bot's role may not view channel %s: allow its role in the channel's permissions", channel)
	}
	if err == nil && c.GuildID != "" && c.GuildID != x.guild {
		return connectors.Errorf(connectors.CodeNotFound, "channel %s is not in this server", channel)
	}
	return err
}

// dm is dm.send: the direct message channel with the member, then a
// keyed post (the nonce).
func (x *Session) dm(ctx adapter.Context, member, key, text string) (any, error) {
	if member == "" || key == "" || strings.TrimSpace(text) == "" {
		return nil, connectors.Errorf(connectors.CodeInvalid, "dm.send needs a member, a key and the text")
	}
	var c dChannel
	if err := x.do(ctx, http.MethodPost, "/users/@me/channels", map[string]any{"recipient_id": member}, &c); err != nil {
		if e := connectors.AsError(err); e != nil && strings.Contains(e.Message, "(50035)") {
			return nil, connectors.Errorf(connectors.CodeNotFound, "there is no member %s", member)
		}
		return nil, err
	}
	x.mu.Lock()
	x.threads[c.ID] = "" // a direct message is no thread
	x.mu.Unlock()
	return x.post(ctx, postArgs{Channel: c.ID, Key: key, Text: text})
}

// dComponent is a message component: an action row (1) holding buttons
// (2).
type dComponent struct {
	Type       int          `json:"type"`
	Style      int          `json:"style,omitempty"`
	Label      string       `json:"label,omitempty"`
	CustomID   string       `json:"custom_id,omitempty"`
	Components []dComponent `json:"components,omitempty"`
}

// Discord's button styles.
const (
	stylePrimary   = 1
	styleSecondary = 2
	styleDanger    = 4
)

// componentsFor is one action row of buttons, at most Discord's five.
func componentsFor(actions []messaging.Action) ([]dComponent, error) {
	if len(actions) > 5 {
		return nil, connectors.Errorf(connectors.CodeInvalid, "Discord takes at most 5 buttons on a message")
	}
	row := dComponent{Type: 1}
	for _, a := range actions {
		if a.ID == "" || a.Label == "" {
			return nil, connectors.Errorf(connectors.CodeInvalid, "give each action its id and label")
		}
		st := styleSecondary
		switch a.Style {
		case "primary":
			st = stylePrimary
		case "danger":
			st = styleDanger
		}
		row.Components = append(row.Components, dComponent{Type: 2, Style: st, Label: a.Label, CustomID: a.ID})
	}
	return []dComponent{row}, nil
}

// actionsOf reads buttons back from a message's components.
func actionsOf(rows []dComponent) []messaging.Action {
	var out []messaging.Action
	for _, r := range rows {
		for _, b := range r.Components {
			if b.Type != 2 || b.CustomID == "" {
				continue
			}
			a := messaging.Action{ID: b.CustomID, Label: b.Label}
			switch b.Style {
			case stylePrimary:
				a.Style = "primary"
			case styleDanger:
				a.Style = "danger"
			}
			out = append(out, a)
		}
	}
	return out
}

// interaction turns a button press (INTERACTION_CREATE of a message
// component) into actionChosen, after acknowledging it (a deferred update,
// so Discord shows no error and the message stays as it is). Its id is
// the interaction's, so a replayed dispatch is one event.
func (x *Session) interaction(ctx adapter.Context, d json.RawMessage, channel func(string) (string, string)) (adapter.Event, bool) {
	var in struct {
		ID        string `json:"id"`
		Type      int    `json:"type"`
		Token     string `json:"token"`
		GuildID   string `json:"guild_id"`
		ChannelID string `json:"channel_id"`
		Member    *struct {
			User dUser `json:"user"`
		} `json:"member"`
		User    *dUser   `json:"user"`
		Message dMessage `json:"message"`
		Data    struct {
			CustomID      string `json:"custom_id"`
			ComponentType int    `json:"component_type"`
		} `json:"data"`
	}
	if json.Unmarshal(d, &in) != nil || in.Type != 3 || in.Data.ComponentType != 2 || in.ID == "" {
		return adapter.Event{}, false
	}
	if in.GuildID != "" && in.GuildID != x.guild {
		return adapter.Event{}, false
	}
	user := ""
	switch {
	case in.Member != nil:
		user = in.Member.User.ID
	case in.User != nil:
		user = in.User.ID
	}
	if in.Token != "" { // best effort: a press not answered shows "interaction failed"
		_ = x.do(ctx, http.MethodPost, "/interactions/"+in.ID+"/"+in.Token+"/callback", map[string]any{"type": 6}, nil)
	}
	src := in.ChannelID
	if src == "" {
		src = in.Message.ChannelID
	}
	ch, thread := channel(src)
	payload := map[string]any{"id": "i-" + in.ID, "channel": ch, "message": in.Message.ID, "action": in.Data.CustomID, "user": user}
	if thread != "" {
		payload["thread"] = thread
	}
	raw, _ := json.Marshal(payload)
	return adapter.Event{Contract: messaging.ContractRef, Name: "actionChosen", ID: "i-" + in.ID, Payload: raw, At: x.o.now()}, true
}
