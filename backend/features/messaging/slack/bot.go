package slack

import (
	"encoding/base64"
	"encoding/json"
	"net/url"
	"strings"
	"time"

	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/messaging"
)

// The bot's parts (forge 26j-3d): the app manifest an administrator makes
// the Axiom Slack app from, joining public channels, direct messages,
// Block Kit buttons and their presses, and the bot's own mentions.

// ManifestURL is where Slack makes an app from a manifest.
const ManifestURL = "https://api.slack.com/apps?new_app=1&manifest_json="

// ActionsBlock is the block id our buttons are posted under.
const ActionsBlock = "axiom_actions"

// BotEvents are the Events API subscriptions the manifest asks for: every
// message in the channels the bot is in (bridges and agents), its
// mentions, reactions and channel changes.
var BotEvents = []string{"app_mention", "message.channels", "message.groups", "message.im", "message.mpim",
	"reaction_added", "reaction_removed", "channel_rename", "channel_archive", "channel_unarchive", "member_joined_channel", "member_left_channel"}

// Manifest is the Axiom Slack app's manifest, its event and interactivity
// request URL the connection's hook.
func Manifest(hook string) []byte {
	m := map[string]any{
		"_metadata":           map[string]any{"major_version": 1, "minor_version": 1},
		"display_information": map[string]any{"name": "Axiom", "description": "Axiom's agents and modes in your channels", "background_color": "#1d2330"},
		"features": map[string]any{
			"bot_user": map[string]any{"display_name": "Axiom", "always_online": true},
			"app_home": map[string]any{"messages_tab_enabled": true, "messages_tab_read_only_enabled": false},
		},
		"oauth_config": map[string]any{"scopes": map[string]any{"bot": Scopes}},
		"settings": map[string]any{
			"event_subscriptions":    map[string]any{"request_url": hook, "bot_events": BotEvents},
			"interactivity":          map[string]any{"is_enabled": true, "request_url": hook},
			"org_deploy_enabled":     false,
			"socket_mode_enabled":    false,
			"token_rotation_enabled": false,
		},
	}
	raw, _ := json.MarshalIndent(m, "", "  ")
	return raw
}

// install is bot.install: a link making the app from its manifest, and
// the manifest itself.
func (x *Session) install() (messaging.Install, error) {
	if x.hook == "" {
		return messaging.Install{}, connectors.Errorf(connectors.CodeInvalid, "the connection has no hook URL yet: bridge a channel with it (or set Settings › System › Connectors › Connector hooks › Public base URL), then ask again")
	}
	raw := Manifest(x.hook)
	return messaging.Install{Kind: messaging.InstallLink, URL: ManifestURL + url.QueryEscape(string(raw)), FileName: "axiom-slack-app.json",
		Data: base64.StdEncoding.EncodeToString(raw),
		Instructions: "As an administrator of the Slack workspace, open the link to make the Axiom app from its manifest (or paste the file at api.slack.com/apps). " +
			"Copy its signing secret into this connection, install it to the workspace and sign in on this connection's form. " +
			"Then invite @Axiom into a channel (/invite @Axiom) or join a public one from Axiom."}, nil
}

// join is channel.join: conversations.join, which Slack allows only for
// public channels.
func (x *Session) join(ctx adapter.Context, channel string) error {
	if channel == "" {
		return connectors.Errorf(connectors.CodeInvalid, "channel.join needs a channel")
	}
	err := x.call(ctx, "conversations.join", url.Values{"channel": {channel}}, nil)
	if e := connectors.AsError(err); e != nil && (strings.HasSuffix(e.Message, "method_not_supported_for_channel_type") || strings.HasSuffix(e.Message, "is_private")) {
		return connectors.Errorf(connectors.CodeInvalid, "channel %s is private: someone there invites @Axiom (/invite @Axiom)", channel)
	}
	return err
}

// dm is dm.send: conversations.open with the member, then a keyed post.
func (x *Session) dm(ctx adapter.Context, member, key, text string) (any, error) {
	if member == "" || key == "" || strings.TrimSpace(text) == "" {
		return nil, connectors.Errorf(connectors.CodeInvalid, "dm.send needs a member, a key and the text")
	}
	var open struct {
		Channel struct {
			ID string `json:"id"`
		} `json:"channel"`
	}
	if err := x.call(ctx, "conversations.open", url.Values{"users": {member}}, &open); err != nil {
		if e := connectors.AsError(err); e != nil && strings.HasSuffix(e.Message, "cannot_dm_bot") {
			return nil, connectors.Errorf(connectors.CodeInvalid, "%s is a bot: it takes no direct messages", member)
		}
		return nil, err
	}
	return x.post(ctx, postArgs{Channel: open.Channel.ID, Key: key, Text: text})
}

// sBlock is a Block Kit block, as far as our buttons go.
type sBlock struct {
	Type     string `json:"type"`
	BlockID  string `json:"block_id"`
	Elements []struct {
		Type     string          `json:"type"`
		ActionID string          `json:"action_id"`
		Value    string          `json:"value"`
		Style    string          `json:"style"`
		Text     json.RawMessage `json:"text"`
	} `json:"elements"`
}

// blocksFor is a message's text as a section with its buttons below.
func blocksFor(text string, actions []messaging.Action) (string, error) {
	var buttons []map[string]any
	for _, a := range actions {
		if a.ID == "" || a.Label == "" {
			return "", connectors.Errorf(connectors.CodeInvalid, "give each action its id and label")
		}
		b := map[string]any{"type": "button", "action_id": a.ID, "value": a.ID, "text": map[string]any{"type": "plain_text", "text": a.Label, "emoji": true}}
		if a.Style == "primary" || a.Style == "danger" {
			b["style"] = a.Style
		}
		buttons = append(buttons, b)
	}
	blocks := []map[string]any{{"type": "actions", "block_id": ActionsBlock, "elements": buttons}}
	if strings.TrimSpace(text) != "" {
		blocks = append([]map[string]any{{"type": "section", "text": map[string]any{"type": "mrkdwn", "text": text}}}, blocks...)
	}
	raw, err := json.Marshal(blocks)
	return string(raw), err
}

// actionsOf reads our buttons back from a message's blocks.
func actionsOf(blocks []sBlock) []messaging.Action {
	var out []messaging.Action
	for _, b := range blocks {
		if b.Type != "actions" || b.BlockID != ActionsBlock {
			continue
		}
		for _, e := range b.Elements {
			if e.Type != "button" {
				continue
			}
			var t struct {
				Text string `json:"text"`
			}
			_ = json.Unmarshal(e.Text, &t)
			out = append(out, messaging.Action{ID: e.ActionID, Label: t.Text, Style: e.Style})
		}
	}
	return out
}

// mentioning sets BotMentioned when the message mentions the bot.
func mentioning(m messaging.Message, self string) messaging.Message {
	if self == "" {
		return m
	}
	for _, id := range m.Mentions {
		if id == self {
			m.BotMentioned = true
		}
	}
	return m
}

// token is s as one subject token, for an event id.
func token(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			return r
		}
		return '_'
	}, s)
}

// blockActions is an interactivity request for a button press.
type blockActions struct {
	Type string `json:"type"`
	User struct {
		ID string `json:"id"`
	} `json:"user"`
	Channel struct {
		ID string `json:"id"`
	} `json:"channel"`
	Container struct {
		MessageTS string `json:"message_ts"`
		ChannelID string `json:"channel_id"`
	} `json:"container"`
	Message *sMessage `json:"message"`
	Actions []struct {
		ActionID string `json:"action_id"`
		BlockID  string `json:"block_id"`
		ActionTS string `json:"action_ts"`
	} `json:"actions"`
}

// pressed turns a block_actions payload into actionChosen, its id from
// the message, the presser and the press's time, so a redelivery is one
// event.
func pressed(form string, at time.Time) ([]adapter.Event, error) {
	v, err := url.ParseQuery(form)
	if err != nil {
		return nil, connectors.Errorf(connectors.CodeInvalid, "the interaction is not readable: %v", err)
	}
	var p blockActions
	if err := json.Unmarshal([]byte(v.Get("payload")), &p); err != nil {
		return nil, connectors.Errorf(connectors.CodeInvalid, "the interaction is not readable: %v", err)
	}
	if p.Type != "block_actions" || len(p.Actions) == 0 {
		return nil, nil
	}
	a := p.Actions[0]
	ch := p.Channel.ID
	if ch == "" {
		ch = p.Container.ChannelID
	}
	msg := p.Container.MessageTS
	thread := ""
	if p.Message != nil {
		if msg == "" {
			msg = p.Message.TS
		}
		if p.Message.ThreadTS != "" && p.Message.ThreadTS != p.Message.TS {
			thread = p.Message.ThreadTS
		}
	}
	if ch == "" || msg == "" || p.User.ID == "" || a.ActionID == "" {
		return nil, nil
	}
	id := token("a-" + msg + "-" + p.User.ID + "-" + a.ActionTS)
	payload := map[string]any{"id": id, "channel": ch, "message": msg, "action": a.ActionID, "user": p.User.ID}
	if thread != "" {
		payload["thread"] = thread
	}
	b, _ := json.Marshal(payload)
	return []adapter.Event{{Contract: messaging.ContractRef, Name: "actionChosen", ID: id, Payload: b, At: at}}, nil
}
