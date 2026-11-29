package teams

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/url"
	"strings"
	"time"

	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/messaging"
)

// The bot's parts (forge 26j-3d). Graph cannot receive a bot's mentions,
// so a Teams connection may also name an Azure Bot (Bot Framework): its
// app id and password. bot.install gives the Teams app package (a zip of
// the manifest and two icons) a Teams administrator uploads; Bot
// Framework's activities reach the connection's hook (the bot's messaging
// endpoint), verified by their JWT; posts with buttons are the bot's
// Adaptive Cards (Action.Submit, so a press comes back as a message
// activity with its value), and direct messages are the bot's one on one
// conversations. Plain posts stay the signed-in person's, through Graph.

// DefaultServiceURL is the Connector API's global address for Teams.
const DefaultServiceURL = "https://smba.trafficmanager.net/teams/"

// ManifestSchema is the Teams app manifest version the package uses.
const ManifestSchema = "https://developer.microsoft.com/en-us/json-schemas/teams/v1.17/MicrosoftTeams.schema.json"

// CardKey is the property an Adaptive Card of ours carries its key in,
// and CardAction the Action.Submit data field naming the button.
const (
	CardKey    = "axiomKey"
	CardAction = "axiomAction"
)

// Accent is the app's colour.
var Accent = color.RGBA{R: 0x3b, G: 0x5b, B: 0xdb, A: 0xff}

// Manifest is the Teams app manifest for the bot appID; site is where its
// developer pages are (the hook's origin).
func Manifest(appID, site string) []byte {
	m := map[string]any{
		"$schema":         ManifestSchema,
		"manifestVersion": "1.17",
		"version":         "1.0.0",
		"id":              appID,
		"developer":       map[string]any{"name": "Axiom", "websiteUrl": site, "privacyUrl": site + "/privacy", "termsOfUseUrl": site + "/terms"},
		"name":            map[string]any{"short": "Axiom", "full": "Axiom agents and modes"},
		"description": map[string]any{"short": "Axiom's agents and modes in your channels",
			"full": "Mention @Axiom to run a mode: it answers in a thread, plans what it would change and acts once you confirm. Agents added to a channel hear every message."},
		"icons":       map[string]any{"color": "color.png", "outline": "outline.png"},
		"accentColor": "#3B5BDB",
		"bots": []any{map[string]any{"botId": appID, "scopes": []string{"team", "groupChat", "personal"}, "supportsFiles": false, "isNotificationOnly": false,
			"commandLists": []any{map[string]any{"scopes": []string{"team", "groupChat"}, "commands": []any{
				map[string]any{"title": "link me", "description": "Link your Axiom account"},
				map[string]any{"title": "help", "description": "What Axiom can do here"}}}}}},
		"permissions":        []string{"identity", "messageTeamMembers"},
		"validDomains":       []string{hostOf(site)},
		"webApplicationInfo": map[string]any{"id": appID, "resource": "https://RscBasedStoreApp"},
		// every channel message reaches the bot, not only its mentions
		"authorization": map[string]any{"permissions": map[string]any{"resourceSpecific": []any{
			map[string]any{"name": "ChannelMessage.Read.Group", "type": "Application"},
			map[string]any{"name": "ChatMessage.Read.Chat", "type": "Application"}}}},
	}
	raw, _ := json.MarshalIndent(m, "", "  ")
	return raw
}

func hostOf(site string) string {
	if u, err := url.Parse(site); err == nil && u.Host != "" {
		return u.Host
	}
	return site
}

// icon is a square icon: the accent with a white bar for color, a white
// bar on transparent for outline.
func icon(size int, filled bool) []byte {
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			c := color.RGBA{}
			if filled {
				c = Accent
			}
			if x > size/3 && x < size*2/3 && y > size/5 && y < size*4/5 {
				c = color.RGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}
			}
			img.SetRGBA(x, y, c)
		}
	}
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.Bytes()
}

// Package is the Teams app package: the manifest and its icons, zipped
// with fixed times so it is the same each time.
func Package(appID, site string) []byte {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, f := range []struct {
		name string
		data []byte
	}{{"manifest.json", Manifest(appID, site)}, {"color.png", icon(192, true)}, {"outline.png", icon(32, false)}} {
		w, _ := z.CreateHeader(&zip.FileHeader{Name: f.name, Method: zip.Deflate, Modified: at})
		_, _ = w.Write(f.data)
	}
	_ = z.Close()
	return b.Bytes()
}

func (x *Session) needBot() error {
	if x.bot == nil {
		return connectors.Errorf(connectors.CodeNotSupported, "this Teams connection has no bot: set its bot app id and password (an Azure Bot whose messaging endpoint is the connection's hook)")
	}
	return nil
}

func (x *Session) serviceURL() string {
	if x.o.BotServiceURL != "" {
		return x.o.BotServiceURL
	}
	return DefaultServiceURL
}

// install is bot.install: the app package to upload.
func (x *Session) install() (messaging.Install, error) {
	if err := x.needBot(); err != nil {
		return messaging.Install{}, err
	}
	if x.st.HookURL == "" {
		return messaging.Install{}, connectors.Errorf(connectors.CodeInvalid, "the connection has no hook URL yet: bridge a channel with it (or set Settings › System › Connectors › Connector hooks › Public base URL), then ask again")
	}
	site := x.st.HookURL
	if u, err := url.Parse(site); err == nil && u.Scheme != "" && u.Host != "" {
		site = u.Scheme + "://" + u.Host
	}
	return messaging.Install{Kind: messaging.InstallPackage, FileName: "axiom-teams-app.zip", Data: base64.StdEncoding.EncodeToString(Package(x.st.BotAppID, site)),
		Instructions: "In the Azure Bot's configuration, set the messaging endpoint to " + x.st.HookURL + " and turn on the Microsoft Teams channel. " +
			"Then, as a Teams administrator, upload this package to your organization's app catalog (Teams admin center › Manage apps › Upload), " +
			"and add the Axiom app to the team: the bot is then in its standard channels."}, nil
}

// join is channel.join: the bot is in every standard channel of a team
// the app was added to, never in a private or shared one, and in a chat
// only when someone there adds the app.
func (x *Session) join(ctx adapter.Context, channel string) error {
	if err := x.needBot(); err != nil {
		return err
	}
	if channel == "" {
		return connectors.Errorf(connectors.CodeInvalid, "channel.join needs a channel")
	}
	if !TeamChannel(channel) {
		return connectors.Errorf(connectors.CodeInvalid, "%s is a chat: someone in it adds the Axiom app", channel)
	}
	cs, err := x.channels(ctx)
	if err != nil {
		return err
	}
	for _, c := range cs {
		if c.ID == channel {
			if c.Kind != messaging.KindChannel {
				return connectors.Errorf(connectors.CodeInvalid, "channel %s is private: a Teams bot is never in a private or shared channel", channel)
			}
			return nil
		}
	}
	return connectors.Errorf(connectors.CodeNotFound, "there is no channel %s in the team", channel)
}

// dm is dm.send: the bot's one on one conversation with the member (an
// Entra object id), then its message.
func (x *Session) dm(ctx adapter.Context, member, key, text string) (any, error) {
	if err := x.needBot(); err != nil {
		return nil, err
	}
	if member == "" || key == "" || strings.TrimSpace(text) == "" {
		return nil, connectors.Errorf(connectors.CodeInvalid, "dm.send needs a member, a key and the text")
	}
	if m, ok := x.memo(key); ok {
		return m, nil
	}
	params := map[string]any{"isGroup": false, "bot": map[string]any{"id": "28:" + x.st.BotAppID}, "members": []any{map[string]any{"id": member}}}
	if x.st.BotTenant != "" {
		params["tenantId"] = x.st.BotTenant
		params["channelData"] = map[string]any{"tenant": map[string]any{"id": x.st.BotTenant}}
	}
	conv, _, err := x.bot.Create(ctx, x.serviceURL(), params)
	if err != nil {
		return nil, err
	}
	id, err := x.bot.Send(ctx, x.serviceURL(), conv, map[string]any{"type": "message", "textFormat": "markdown", "text": text})
	if err != nil {
		return nil, err
	}
	m := messaging.Message{ID: id, Channel: conv, Key: key, Author: messaging.Author{ID: x.st.BotAppID, Name: "Axiom", Bot: true}, Text: text, Posted: x.o.now().UTC().Format(time.RFC3339Nano)}
	x.remember(key, m)
	return m, nil
}

func (x *Session) memo(key string) (messaging.Message, bool) {
	x.mu.Lock()
	defer x.mu.Unlock()
	m, ok := x.sent[key]
	return m, ok
}

func (x *Session) remember(key string, m messaging.Message) {
	x.mu.Lock()
	x.sent[key] = m
	x.mu.Unlock()
}

// Card is an Adaptive Card of the text with a Submit button per action,
// carrying the key.
func Card(text, key string, actions []messaging.Action) (map[string]any, error) {
	var acts []any
	for _, a := range actions {
		if a.ID == "" || a.Label == "" {
			return nil, connectors.Errorf(connectors.CodeInvalid, "give each action its id and label")
		}
		act := map[string]any{"type": "Action.Submit", "title": a.Label, "data": map[string]any{CardAction: a.ID}}
		switch a.Style {
		case "primary":
			act["style"] = "positive"
		case "danger":
			act["style"] = "destructive"
		}
		acts = append(acts, act)
	}
	return map[string]any{"type": "AdaptiveCard", "$schema": "http://adaptivecards.io/schemas/adaptive-card.json", "version": "1.4",
		"body": []any{map[string]any{"type": "TextBlock", "text": text, "wrap": true}}, "actions": acts, CardKey: key}, nil
}

// card is message.post with actions: the bot's Adaptive Card in the
// channel (a new thread) or a thread (its reply chain).
func (x *Session) card(ctx adapter.Context, a postArgs) (any, error) {
	if err := x.needBot(); err != nil {
		return nil, err
	}
	if a.Channel == "" || a.Key == "" {
		return nil, connectors.Errorf(connectors.CodeInvalid, "message.post needs a channel and a key")
	}
	if m, ok := x.memo(a.Key); ok {
		return m, nil
	}
	c, err := Card(a.Text, a.Key, a.Actions)
	if err != nil {
		return nil, err
	}
	conv, thread := a.Channel, ""
	if a.Thread != "" && TeamChannel(a.Channel) {
		thread = threadOf(a.Thread)
		conv += ";messageid=" + thread
	}
	id, err := x.bot.Send(ctx, x.serviceURL(), conv, map[string]any{"type": "message", "attachments": []any{map[string]any{"contentType": "application/vnd.microsoft.card.adaptive", "content": c}}})
	if err != nil {
		return nil, err
	}
	m := messaging.Message{ID: id, Channel: a.Channel, Key: a.Key, Author: messaging.Author{ID: x.st.BotAppID, Name: "Axiom", Bot: true}, Text: a.Text, Actions: a.Actions, Posted: x.o.now().UTC().Format(time.RFC3339Nano)}
	if thread != "" {
		m.Thread, m.ID = thread, thread+"_"+id
	}
	x.remember(a.Key, m)
	return m, nil
}

// mentioning sets BotMentioned on a Graph message mentioning the bot (an
// application mention of its app id).
func (x *Session) mentioning(g gMessage, m messaging.Message) messaging.Message {
	if x.st.BotAppID == "" {
		return m
	}
	for _, mn := range g.Mentions {
		if mn.Mentioned.Application != nil && strings.EqualFold(mn.Mentioned.Application.ID, x.st.BotAppID) {
			m.BotMentioned = true
		}
	}
	return m
}

// bfActivity is a Bot Framework activity, as far as the bot reads it.
type bfActivity struct {
	Type       string `json:"type"`
	ID         string `json:"id"`
	Timestamp  string `json:"timestamp"`
	ServiceURL string `json:"serviceUrl"`
	Text       string `json:"text"`
	ReplyToID  string `json:"replyToId"`
	From       struct {
		ID          string `json:"id"`
		Name        string `json:"name"`
		AadObjectID string `json:"aadObjectId"`
	} `json:"from"`
	Recipient struct {
		ID string `json:"id"`
	} `json:"recipient"`
	Conversation struct {
		ID               string `json:"id"`
		ConversationType string `json:"conversationType"`
	} `json:"conversation"`
	ChannelData struct {
		Channel *struct {
			ID string `json:"id"`
		} `json:"channel"`
		EventType string `json:"eventType"`
	} `json:"channelData"`
	Entities []struct {
		Type      string `json:"type"`
		Text      string `json:"text"`
		Mentioned struct {
			ID          string `json:"id"`
			Name        string `json:"name"`
			AadObjectID string `json:"aadObjectId"`
		} `json:"mentioned"`
	} `json:"entities"`
	Value json.RawMessage `json:"value"`
}

// where is an activity's channel (a team channel's id, else the
// conversation's) and the thread root it is in ("" for a chat).
func (a bfActivity) where() (channel, root string) {
	conv, msg, _ := strings.Cut(a.Conversation.ID, ";messageid=")
	channel = conv
	if a.ChannelData.Channel != nil && a.ChannelData.Channel.ID != "" {
		channel = a.ChannelData.Channel.ID
	}
	if TeamChannel(channel) {
		root = msg
	}
	return channel, root
}

// activity verifies a Bot Framework activity and gives its event: a
// message is messagePosted (botMentioned when it mentions the bot, its id
// the one Graph's notification gives, so the two are one event), a
// card's Submit actionChosen, a conversation update channelChanged.
func (r receiver) activity(ctx adapter.Context, st Settings, cb adapter.Callback) ([]adapter.Event, error) {
	var a bfActivity
	if err := json.Unmarshal(cb.Body, &a); err != nil {
		return nil, connectors.Errorf(connectors.CodeInvalid, "the activity is not readable")
	}
	if err := r.bf.Verify(ctx, cb.Header.Get("Authorization"), st.BotAppID, a.ServiceURL); err != nil {
		return nil, connectors.Errorf(connectors.CodeAuth, "the activity's token: %v", err)
	}
	at := cb.ReceivedAt
	if t, err := time.Parse(time.RFC3339Nano, a.Timestamp); err == nil {
		at = t
	}
	channel, root := a.where()
	mk := func(name, id string, payload map[string]any) []adapter.Event {
		payload["id"], payload["channel"] = id, channel
		raw, _ := json.Marshal(payload)
		return []adapter.Event{{Contract: messaging.ContractRef, Name: name, ID: id, Payload: raw, At: at}}
	}
	user := a.From.AadObjectID
	if user == "" {
		user = a.From.ID
	}
	switch a.Type {
	case "message":
		var v map[string]any
		if len(a.Value) > 0 && json.Unmarshal(a.Value, &v) == nil {
			action, _ := v[CardAction].(string)
			if action == "" || a.ReplyToID == "" {
				return nil, nil
			}
			msg := a.ReplyToID
			p := map[string]any{"action": action, "user": user}
			if root != "" && root != msg {
				p["thread"] = root
				msg = root + "_" + msg
			}
			p["message"] = msg
			return mk("actionChosen", "a-"+short(channel)+"-"+tokenOf(a.ID), p), nil
		}
		if a.ID == "" {
			return nil, nil
		}
		id := a.ID
		m := messaging.Message{Channel: channel, Author: messaging.Author{ID: user, Name: a.From.Name}, Posted: at.UTC().Format(time.RFC3339Nano)}
		if root != "" && root != a.ID {
			m.Thread = root
			id = root + "_" + a.ID
		}
		m.ID = id
		text := a.Text
		for _, e := range a.Entities {
			if e.Type != "mention" || e.Text == "" {
				continue
			}
			who := e.Mentioned.AadObjectID
			if e.Mentioned.ID == a.Recipient.ID || strings.EqualFold(strings.TrimPrefix(e.Mentioned.ID, "28:"), st.BotAppID) {
				m.BotMentioned = true
				who = e.Mentioned.Name
			} else if who != "" {
				m.Mentions = append(m.Mentions, who)
			}
			if who == "" {
				who = e.Mentioned.Name
			}
			text = strings.Replace(text, e.Text, "@"+who, 1)
		}
		m.Text = strings.TrimSpace(text)
		return mk("messagePosted", "p-"+short(channel)+"-"+strings.ReplaceAll(id, "_", "-"), map[string]any{"message": m}), nil
	case "conversationUpdate":
		return mk("channelChanged", "c-"+short(channel)+"-"+tokenOf(a.ID), map[string]any{}), nil
	}
	return nil, nil
}

// tokenOf is s as one subject token.
func tokenOf(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			return r
		}
		return '_'
	}, s)
}
