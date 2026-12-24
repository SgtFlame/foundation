// Package slack is the chat.slack connector type (forge 26g):
// chat.messaging@1 on Slack's Web API with the bot token the
// connection's Slack sign-in gives, and the Events API pushed to the
// connection's hook.
//
//   - channels.list: conversations.list (public, private, group and
//     direct conversations the bot is in or may see); members.list:
//     conversations.members named from users.list.
//   - messages.list: conversations.history (top level) or
//     conversations.replies (a thread, its first message left out),
//     oldest first. Slack gives no changes since a point, so the cursor is
//     a messaging.DigestCursor over the window listed: listing from its
//     oldest message again tells what was posted, edited, reacted to or
//     deleted (a thread's first message deleted with replies is Slack's
//     tombstone, reported deleted). A cursor older than CursorAge is
//     cursor_expired.
//   - message.post: chat.postMessage carrying our key in the message's
//     metadata (event type axiom_post), looked up first in the channel's
//     or thread's latest messages, so a retry posts once. With files, the
//     upload is completed into the channel (files.completeUploadExternal
//     with the text as its comment) and the message it made is given the
//     key by chat.update.
//   - message.edit and message.delete: chat.update and chat.delete;
//     reactions: reactions.add and reactions.remove, already_reacted and
//     no_reaction taken as done; file.upload: files.getUploadURLExternal
//     and the upload, completed by the post.
//   - Text: Slack's escaping, <@U…> mentions as @U… and <url|text> links
//     as Markdown links, both ways.
//   - Errors: Slack's ok:false codes mapped to connector codes; a 429's
//     Retry-After is rateLimited with that wait.
//   - Events (Receive): the Events API's event_callback verified with the
//     app's signing secret (verify.Slack); message, message_changed and
//     message_deleted, reaction_added and reaction_removed, and channel
//     and membership events as channelChanged. Slack's url_verification is
//     answered by the Challenger. Slack has no API to register a hook:
//     the hook URL is pasted into the Slack app's Event Subscriptions.
//   - The bot (bot.go, forge 26j-3d): bot.install is a link making the
//     Axiom Slack app from its manifest (the hook as its event and
//     interactivity URL); channel.join is conversations.join (public
//     channels only); dm.send is conversations.open and a keyed post;
//     posts with actions carry a Block Kit actions block, read back as
//     actions; a button press (the interactivity request, signed like an
//     event) is actionChosen; a message mentioning the bot (the event's
//     authorization, or auth.test in a list) has botMentioned.
package slack

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	oauthproviders "github.com/SgtFlame/foundation/backend/features/connectors/oauth/providers"
	"github.com/SgtFlame/foundation/backend/features/messaging"
)

// TypeID is the connector type.
const TypeID = "chat.slack"

// BaseURL is Slack's Web API.
const BaseURL = "https://slack.com/api"

// CursorAge is how long a messages.list cursor is good for.
const CursorAge = 7 * 24 * time.Hour

// MetadataType is the metadata event type our posts carry their key in.
const MetadataType = "axiom_post"

// Scheme is the hook's signature scheme.
const Scheme = "slack"

// SettingsSchema is chat.slack's settings: the app's signing secret, for
// the Events API pushed to the hook.
const SettingsSchema = `{"type":"object","properties":{
  "signingSecret":{"type":"secret","title":"Signing secret","description":"The Slack app's signing secret (Basic Information › App Credentials), which signs every event Slack pushes to this connection's hook"}}}`

// Scopes are the bot token scopes the sign-in asks for.
var Scopes = []string{"channels:read", "channels:history", "groups:read", "groups:history", "im:read", "im:history",
	"chat:write", "reactions:read", "reactions:write", "files:read", "files:write", "users:read", "users:read.email", "team:read",
	// the bot's (forge 26j-3d): mentions, joining public channels, direct
	// messages, and agents signing their posts with their own names
	"app_mentions:read", "channels:join", "im:write", "chat:write.customize"}

// Type is chat.slack.
func Type() connectors.Type {
	return connectors.Type{
		ID: TypeID, Contracts: []string{messaging.ContractRef}, Source: connectors.SourceBuiltin, Settings: json.RawMessage(SettingsSchema),
		Receives: Scheme,
		OAuth:    &connectors.OAuth{Provider: oauthproviders.Slack, Scopes: Scopes},
		Meta:     connectors.Meta{Title: "Slack", Description: "A Slack workspace as the Axiom Slack app, signed in with Slack: implements chat.messaging@1 with the channels and members the app sees, messages of a channel or thread and the changes since a cursor, keyed posts (a retry posts once), edits and deletes of the app's own messages, reactions and file uploads. Slack pushes every message, edit, delete, reaction and channel change to the connection's hook once its URL is pasted into the Slack app's Event Subscriptions with the signing secret set here, so a Nexus channel bridged to a Slack channel follows it within seconds. As a bot it gives the app's manifest to install from, joins public channels, sends direct messages, posts Block Kit buttons and raises each press, and flags messages that mention it.", Tags: []string{"chat", "messaging", "slack", "bridge"}},
	}
}

// Settings are what a connection resolves to.
type Settings struct {
	AccessToken   string `json:"accessToken"`
	ExpiresAt     string `json:"expiresAt"`
	SigningSecret string `json:"signingSecret"`
	// HookURL is the connection's hook, for the app manifest (forge
	// 26j-3d); empty until a trigger listens to the connection.
	HookURL string `json:"hookUrl"`
}

// Options are for tests: HTTP the client, Base the Web API's address
// (BaseURL when empty), Now the clock.
type Options struct {
	HTTP *http.Client
	Base string
	Now  func() time.Time
}

func (o Options) base() string {
	if o.Base != "" {
		return strings.TrimRight(o.Base, "/")
	}
	return BaseURL
}

func (o Options) now() time.Time {
	if o.Now != nil {
		return o.Now()
	}
	return time.Now()
}

// Impl is the adapter implementation: calls, events and the URL check.
func Impl(o Options) adapter.Impl {
	return adapter.Impl{Type: TypeID,
		Open: func(ctx adapter.Context, conn adapter.Connection) (adapter.Session, error) {
			return Open(conn, o)
		},
		Receive:   receiver{o},
		Challenge: receiver{o},
	}
}

func readSettings(conn adapter.Connection) (Settings, error) {
	var st Settings
	if len(conn.Settings) > 0 {
		if err := json.Unmarshal(conn.Settings, &st); err != nil {
			return st, connectors.Errorf(connectors.CodeInvalid, "the connection's settings are not valid: %v", err)
		}
	}
	return st, nil
}

// Open opens a connection's session.
func Open(conn adapter.Connection, o Options) (*Session, error) {
	st, err := readSettings(conn)
	if err != nil {
		return nil, err
	}
	if st.AccessToken == "" {
		return nil, connectors.Errorf(connectors.CodeAuth, "the connection is not signed in to Slack: sign in on its form")
	}
	hc := &http.Client{Timeout: 30 * time.Second}
	if o.HTTP != nil {
		hc = o.HTTP
	}
	return &Session{o: o, base: o.base(), token: st.AccessToken, hook: st.HookURL, hc: hc}, nil
}

// Session is one connection's workspace.
type Session struct {
	o     Options
	base  string
	token string
	hook  string
	hc    *http.Client

	mu    sync.Mutex
	self  string
	users map[string]sUser
}

func (x *Session) Close() error { return nil }

// maxBody caps one answer read.
const maxBody = 16 << 20

// call posts a Web API method with form values and decodes its answer
// into out; ok:false and 429 become connector errors.
func (x *Session) call(ctx adapter.Context, method string, form url.Values, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, x.base+"/"+method, strings.NewReader(form.Encode()))
	if err != nil {
		return connectors.Errorf(connectors.CodeInvalid, "%s: %v", method, err)
	}
	req.Header.Set("Authorization", "Bearer "+x.token)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := x.hc.Do(req)
	if err != nil {
		return connectors.Errorf(connectors.CodeUnavailable, "%s: Slack could not be reached: %v", method, err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxBody))
	if err != nil {
		return connectors.Errorf(connectors.CodeUnavailable, "%s: Slack could not be reached: %v", method, err)
	}
	if res.StatusCode == http.StatusTooManyRequests {
		ce := &connectors.Error{Code: connectors.CodeRateLimited, Message: method + ": Slack's rate limit was reached", RetryAfterMs: 30_000}
		if n, err := strconv.Atoi(res.Header.Get("Retry-After")); err == nil && n > 0 {
			ce.RetryAfterMs = int64(n) * 1000
		}
		return ce
	}
	if res.StatusCode >= 500 {
		return connectors.Errorf(connectors.CodeUnavailable, "%s: Slack answered %d", method, res.StatusCode)
	}
	var head struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal(raw, &head); err != nil {
		return connectors.Errorf(connectors.CodeUnavailable, "%s: Slack's answer is not readable: %v", method, err)
	}
	if !head.OK {
		return fail(method, head.Error)
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			return connectors.Errorf(connectors.CodeUnavailable, "%s: Slack's answer is not readable: %v", method, err)
		}
	}
	return nil
}

// fail maps Slack's error codes to connector errors.
func fail(method, code string) error {
	c := connectors.CodeInvalid
	msg := method + ": Slack refused: " + code
	switch code {
	case "channel_not_found", "thread_not_found", "message_not_found", "file_not_found", "user_not_found":
		c = connectors.CodeNotFound
	case "invalid_auth", "not_authed", "token_revoked", "token_expired", "account_inactive", "missing_scope", "no_permission", "org_login_required":
		c = connectors.CodeAuth
	case "ratelimited":
		return &connectors.Error{Code: connectors.CodeRateLimited, Message: msg, RetryAfterMs: 30_000}
	case "internal_error", "fatal_error", "service_unavailable", "request_timeout":
		c = connectors.CodeUnavailable
	case "not_in_channel":
		msg += " (invite the Axiom app into the channel)"
	}
	return connectors.Errorf(c, "%s", msg)
}

// Call runs one chat.messaging operation.
func (x *Session) Call(ctx adapter.Context, op string, args json.RawMessage) (json.RawMessage, error) {
	var out any
	var err error
	switch op {
	case "check":
		_, err = x.whoami(ctx)
		out = map[string]bool{"ok": true}
		if err == nil {
			_, err = x.channels(ctx)
		}
	case "channels.list":
		var cs []messaging.Channel
		cs, err = x.channels(ctx)
		out = map[string]any{"channels": cs}
	case "members.list":
		var a struct{ Channel string }
		if err = decode(args, &a); err == nil {
			var ms []messaging.Member
			ms, err = x.members(ctx, a.Channel)
			out = map[string]any{"members": ms}
		}
	case "messages.list":
		var a listArgs
		if err = decode(args, &a); err == nil {
			out, err = x.list(ctx, a)
		}
	case "message.post":
		var a postArgs
		if err = decode(args, &a); err == nil {
			out, err = x.post(ctx, a)
		}
	case "message.edit":
		var a struct{ Channel, ID, Text string }
		if err = decode(args, &a); err == nil {
			out, err = x.edit(ctx, a.Channel, a.ID, a.Text)
		}
	case "message.delete":
		var a struct{ Channel, ID string }
		if err = decode(args, &a); err == nil {
			err = x.call(ctx, "chat.delete", url.Values{"channel": {a.Channel}, "ts": {a.ID}}, nil)
			deleted := err == nil
			if e := connectors.AsError(err); e != nil && e.Code == connectors.CodeNotFound && strings.Contains(e.Message, "message_not_found") {
				err = nil
			}
			out = map[string]bool{"deleted": deleted}
		}
	case "reaction.add", "reaction.remove":
		var a struct{ Channel, ID, Emoji string }
		if err = decode(args, &a); err == nil {
			method := "reactions.add"
			if op == "reaction.remove" {
				method = "reactions.remove"
			}
			err = x.call(ctx, method, url.Values{"channel": {a.Channel}, "timestamp": {a.ID}, "name": {messaging.ShortNameOf(a.Emoji)}}, nil)
			if e := connectors.AsError(err); e != nil && (strings.HasSuffix(e.Message, "already_reacted") || strings.HasSuffix(e.Message, "no_reaction")) {
				err = nil
			}
			out = map[string]bool{"ok": true}
		}
	case "file.upload":
		var a struct{ Channel, Name, ContentType, Data string }
		if err = decode(args, &a); err == nil {
			out, err = x.upload(ctx, a.Name, a.ContentType, a.Data)
		}
	case "bot.install":
		out, err = x.install()
	case "channel.join":
		var a struct{ Channel string }
		if err = decode(args, &a); err == nil {
			err = x.join(ctx, a.Channel)
			out = map[string]bool{"ok": true}
		}
	case "dm.send":
		var a struct{ Member, Key, Text string }
		if err = decode(args, &a); err == nil {
			out, err = x.dm(ctx, a.Member, a.Key, a.Text)
		}
	default:
		return nil, connectors.Errorf(connectors.CodeNotSupported, "%s is not a chat.messaging operation", op)
	}
	if err != nil {
		return nil, err
	}
	return json.Marshal(out)
}

func decode(raw json.RawMessage, into any) error {
	if len(raw) == 0 {
		return nil
	}
	if err := json.Unmarshal(raw, into); err != nil {
		return connectors.Errorf(connectors.CodeInvalid, "the arguments are not valid: %v", err)
	}
	return nil
}

// whoami is the bot's own member id (auth.test), kept for the session.
func (x *Session) whoami(ctx adapter.Context) (string, error) {
	x.mu.Lock()
	self := x.self
	x.mu.Unlock()
	if self != "" {
		return self, nil
	}
	var a struct {
		UserID string `json:"user_id"`
	}
	if err := x.call(ctx, "auth.test", url.Values{}, &a); err != nil {
		return "", err
	}
	x.mu.Lock()
	x.self = a.UserID
	x.mu.Unlock()
	return a.UserID, nil
}

type sUser struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	RealName string `json:"real_name"`
	IsBot    bool   `json:"is_bot"`
	Deleted  bool   `json:"deleted"`
	Profile  struct {
		Email       string `json:"email"`
		DisplayName string `json:"display_name"`
		RealName    string `json:"real_name"`
		Image72     string `json:"image_72"`
	} `json:"profile"`
}

func (u sUser) display() string {
	for _, n := range []string{u.Profile.DisplayName, u.RealName, u.Profile.RealName, u.Name} {
		if n != "" {
			return n
		}
	}
	return u.ID
}

// directory is the workspace's members by id, read once per session.
func (x *Session) directory(ctx adapter.Context) (map[string]sUser, error) {
	x.mu.Lock()
	us := x.users
	x.mu.Unlock()
	if us != nil {
		return us, nil
	}
	us = map[string]sUser{}
	form := url.Values{"limit": {"200"}}
	for {
		var page struct {
			Members []sUser `json:"members"`
			Meta    struct {
				Next string `json:"next_cursor"`
			} `json:"response_metadata"`
		}
		if err := x.call(ctx, "users.list", form, &page); err != nil {
			return nil, err
		}
		for _, u := range page.Members {
			us[u.ID] = u
		}
		if page.Meta.Next == "" {
			break
		}
		form.Set("cursor", page.Meta.Next)
	}
	x.mu.Lock()
	x.users = us
	x.mu.Unlock()
	return us, nil
}

// userInfo reads one member (users.info), for an event's author.
func (x *Session) userInfo(ctx adapter.Context, id string) (sUser, bool) {
	var a struct {
		User sUser `json:"user"`
	}
	if err := x.call(ctx, "users.info", url.Values{"user": {id}}, &a); err != nil {
		return sUser{}, false
	}
	return a.User, true
}

type sChannel struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	IsPrivate  bool   `json:"is_private"`
	IsIM       bool   `json:"is_im"`
	IsMPIM     bool   `json:"is_mpim"`
	IsArchived bool   `json:"is_archived"`
	User       string `json:"user"`
	NumMembers int    `json:"num_members"`
	Topic      struct {
		Value string `json:"value"`
	} `json:"topic"`
}

func (x *Session) channels(ctx adapter.Context) ([]messaging.Channel, error) {
	form := url.Values{"types": {"public_channel,private_channel,mpim,im"}, "limit": {"200"}}
	out := []messaging.Channel{}
	var dir map[string]sUser
	for {
		var page struct {
			Channels []sChannel `json:"channels"`
			Meta     struct {
				Next string `json:"next_cursor"`
			} `json:"response_metadata"`
		}
		if err := x.call(ctx, "conversations.list", form, &page); err != nil {
			return nil, err
		}
		for _, c := range page.Channels {
			mc := messaging.Channel{ID: c.ID, Name: c.Name, Kind: messaging.KindChannel, Topic: c.Topic.Value, Members: c.NumMembers, Archived: c.IsArchived}
			switch {
			case c.IsIM:
				mc.Kind = messaging.KindDirect
				if dir == nil {
					dir, _ = x.directory(ctx)
				}
				mc.Name = c.User
				if u, ok := dir[c.User]; ok {
					mc.Name = u.display()
				}
			case c.IsMPIM:
				mc.Kind = messaging.KindGroup
			case c.IsPrivate:
				mc.Kind = messaging.KindPrivate
			}
			out = append(out, mc)
		}
		if page.Meta.Next == "" {
			return out, nil
		}
		form.Set("cursor", page.Meta.Next)
	}
}

func (x *Session) members(ctx adapter.Context, channel string) ([]messaging.Member, error) {
	dir, err := x.directory(ctx)
	if err != nil {
		return nil, err
	}
	member := func(id string) messaging.Member {
		u, ok := dir[id]
		if !ok {
			return messaging.Member{ID: id, Name: id}
		}
		return messaging.Member{ID: id, Name: u.display(), Email: u.Profile.Email, Bot: u.IsBot}
	}
	out := []messaging.Member{}
	if channel == "" {
		for id, u := range dir {
			if !u.Deleted {
				out = append(out, member(id))
			}
		}
		return out, nil
	}
	form := url.Values{"channel": {channel}, "limit": {"200"}}
	for {
		var page struct {
			Members []string `json:"members"`
			Meta    struct {
				Next string `json:"next_cursor"`
			} `json:"response_metadata"`
		}
		if err := x.call(ctx, "conversations.members", form, &page); err != nil {
			return nil, err
		}
		for _, id := range page.Members {
			out = append(out, member(id))
		}
		if page.Meta.Next == "" {
			return out, nil
		}
		form.Set("cursor", page.Meta.Next)
	}
}

// sMessage is a message as the Web API and the Events API give it.
type sMessage struct {
	Type     string `json:"type"`
	Subtype  string `json:"subtype"`
	TS       string `json:"ts"`
	ThreadTS string `json:"thread_ts"`
	User     string `json:"user"`
	BotID    string `json:"bot_id"`
	Username string `json:"username"`
	Text     string `json:"text"`
	Edited   *struct {
		TS string `json:"ts"`
	} `json:"edited"`
	ReplyCount int `json:"reply_count"`
	Reactions  []struct {
		Name  string   `json:"name"`
		Count int      `json:"count"`
		Users []string `json:"users"`
	} `json:"reactions"`
	Files []struct {
		ID       string `json:"id"`
		Name     string `json:"name"`
		Title    string `json:"title"`
		Mimetype string `json:"mimetype"`
		Size     int64  `json:"size"`
		URL      string `json:"url_private"`
	} `json:"files"`
	Metadata *struct {
		EventType    string         `json:"event_type"`
		EventPayload map[string]any `json:"event_payload"`
	} `json:"metadata"`
	BotProfile *struct {
		Name string `json:"name"`
	} `json:"bot_profile"`
	Blocks []sBlock `json:"blocks"`
}

// tombstone is a deleted thread start Slack keeps for its replies.
func (m sMessage) tombstone() bool { return m.Subtype == "tombstone" }

// key is the key our post carries in its metadata.
func (m sMessage) key() string {
	if m.Metadata == nil || m.Metadata.EventType != MetadataType {
		return ""
	}
	k, _ := m.Metadata.EventPayload["key"].(string)
	return k
}

// convert is a Slack message as chat.messaging carries it.
func convert(m sMessage, channel string, dir map[string]sUser) messaging.Message {
	out := messaging.Message{ID: m.TS, Channel: channel, Key: m.key(), Text: FromSlack(m.Text), Posted: tsTime(m.TS), Replies: m.ReplyCount}
	if m.ThreadTS != "" && m.ThreadTS != m.TS {
		out.Thread = m.ThreadTS
	}
	if m.Edited != nil {
		out.Edited = tsTime(m.Edited.TS)
	}
	out.Author = messaging.Author{ID: m.User}
	if u, ok := dir[m.User]; ok {
		out.Author.Name, out.Author.Bot = u.display(), u.IsBot
		if strings.HasPrefix(u.Profile.Image72, "https://") {
			out.Author.Avatar = u.Profile.Image72
		}
	}
	if m.User == "" {
		out.Author.ID, out.Author.Bot = m.BotID, true
	}
	if out.Author.Name == "" {
		switch {
		case m.Username != "":
			out.Author.Name = m.Username
		case m.BotProfile != nil:
			out.Author.Name = m.BotProfile.Name
		}
	}
	if m.BotID != "" {
		out.Author.Bot = true
	}
	out.Mentions = Mentions(m.Text)
	for _, f := range m.Files {
		name := f.Name
		if name == "" {
			name = f.Title
		}
		out.Files = append(out.Files, messaging.File{ID: f.ID, Name: name, Size: f.Size, ContentType: f.Mimetype, URL: f.URL})
	}
	for _, r := range m.Reactions {
		out.Reactions = append(out.Reactions, messaging.Reaction{Emoji: messaging.ReactionOf(r.Name), Count: r.Count, Users: r.Users})
	}
	out.Actions = actionsOf(m.Blocks)
	return out
}

// tsTime is a Slack timestamp as RFC 3339.
func tsTime(ts string) string {
	sec, frac, _ := strings.Cut(ts, ".")
	s, err := strconv.ParseInt(sec, 10, 64)
	if err != nil {
		return ""
	}
	var ns int64
	if frac != "" {
		f := (frac + "000000000")[:9]
		ns, _ = strconv.ParseInt(f, 10, 64)
	}
	return time.Unix(s, ns).UTC().Format(time.RFC3339Nano)
}

type listArgs struct {
	Channel string `json:"channel"`
	Thread  string `json:"thread"`
	Since   string `json:"since"`
	Limit   int    `json:"limit"`
}

// read reads a channel's top-level messages (or a thread's replies) from
// oldest (inclusive, "" for the latest limit), oldest first.
func (x *Session) read(ctx adapter.Context, channel, thread, oldest string, limit int) ([]sMessage, error) {
	method := "conversations.history"
	form := url.Values{"channel": {channel}, "include_all_metadata": {"true"}}
	if thread != "" {
		method = "conversations.replies"
		form.Set("ts", thread)
	}
	if oldest != "" {
		form.Set("oldest", oldest)
		form.Set("inclusive", "true")
		form.Set("limit", "200")
	} else {
		form.Set("limit", strconv.Itoa(limit))
		if thread != "" {
			form.Set("limit", "1000")
		}
	}
	var all []sMessage
	for pages := 0; pages < 10; pages++ {
		var page struct {
			Messages []sMessage `json:"messages"`
			HasMore  bool       `json:"has_more"`
			Meta     struct {
				Next string `json:"next_cursor"`
			} `json:"response_metadata"`
		}
		if err := x.call(ctx, method, form, &page); err != nil {
			return nil, err
		}
		all = append(all, page.Messages...)
		if page.Meta.Next == "" || (oldest == "" && thread == "") {
			break
		}
		form.Set("cursor", page.Meta.Next)
	}
	var out []sMessage
	for _, m := range all {
		if thread != "" && m.TS == thread {
			continue // the thread's first message
		}
		if thread == "" && m.ThreadTS != "" && m.ThreadTS != m.TS && m.Subtype != "thread_broadcast" {
			continue
		}
		if m.tombstone() {
			continue
		}
		out = append(out, m)
	}
	if thread == "" { // history is newest first
		for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
			out[i], out[j] = out[j], out[i]
		}
	}
	if oldest == "" && len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out, nil
}

func (x *Session) list(ctx adapter.Context, a listArgs) (any, error) {
	if a.Channel == "" {
		return nil, connectors.Errorf(connectors.CodeInvalid, "messages.list needs a channel")
	}
	limit := a.Limit
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	dir, err := x.directory(ctx)
	if err != nil {
		return nil, err
	}
	now := x.o.now()
	self, _ := x.whoami(ctx)
	conv := func(ms []sMessage) []messaging.Message {
		out := make([]messaging.Message, 0, len(ms))
		for _, m := range ms {
			out = append(out, mentioning(convert(m, a.Channel, dir), self))
		}
		return out
	}
	if a.Since == "" {
		ms, err := x.read(ctx, a.Channel, a.Thread, "", limit)
		if err != nil {
			return nil, err
		}
		msgs := conv(ms)
		return map[string]any{"messages": msgs, "cursor": messaging.NewDigestCursor(now, "", msgs)}, nil
	}
	c, err := messaging.ParseDigestCursor(a.Since, now, CursorAge)
	if err != nil {
		return nil, err
	}
	ms, err := x.read(ctx, a.Channel, a.Thread, c.Oldest, limit)
	if err != nil {
		return nil, err
	}
	msgs := conv(ms)
	changed, deleted := c.Changes(msgs)
	if changed == nil {
		changed = []messaging.Message{}
	}
	window := msgs
	if len(window) > 200 {
		window = window[len(window)-200:]
	}
	oldest := c.Oldest
	if len(window) > 0 && len(window) < len(msgs) {
		oldest = window[0].ID
	}
	return map[string]any{"messages": changed, "deleted": deleted, "cursor": messaging.NewDigestCursor(now, oldest, window)}, nil
}

type postArgs struct {
	Channel string   `json:"channel"`
	Key     string   `json:"key"`
	Text    string   `json:"text"`
	Thread  string   `json:"thread"`
	Files   []string `json:"files"`
	// Actions are buttons, posted as a Block Kit actions block (26j-3d).
	Actions []messaging.Action `json:"actions"`
}

// lookup finds a message of ours in the channel's or thread's latest
// messages, by key or by one of its files.
func (x *Session) lookup(ctx adapter.Context, channel, thread, key string, files []string) (*sMessage, error) {
	form := url.Values{"channel": {channel}, "include_all_metadata": {"true"}, "limit": {"100"}}
	method := "conversations.history"
	if thread != "" {
		method = "conversations.replies"
		form.Set("ts", thread)
		form.Set("limit", "1000")
	}
	var page struct {
		Messages []sMessage `json:"messages"`
	}
	if err := x.call(ctx, method, form, &page); err != nil {
		return nil, err
	}
	for i := range page.Messages {
		m := page.Messages[i]
		if key != "" && m.key() == key {
			return &m, nil
		}
		for _, f := range m.Files {
			for _, id := range files {
				if f.ID == id {
					return &m, nil
				}
			}
		}
	}
	return nil, nil
}

func metadata(key string) string {
	raw, _ := json.Marshal(map[string]any{"event_type": MetadataType, "event_payload": map[string]string{"key": key}})
	return string(raw)
}

func (x *Session) post(ctx adapter.Context, a postArgs) (any, error) {
	if a.Channel == "" || a.Key == "" {
		return nil, connectors.Errorf(connectors.CodeInvalid, "message.post needs a channel and a key")
	}
	dir, err := x.directory(ctx)
	if err != nil {
		return nil, err
	}
	found, err := x.lookup(ctx, a.Channel, a.Thread, a.Key, a.Files)
	if err != nil {
		return nil, err
	}
	if found != nil && found.key() == a.Key {
		return convert(*found, a.Channel, dir), nil
	}
	text := ToSlack(a.Text)
	if len(a.Files) > 0 {
		if found == nil {
			var files []map[string]string
			for _, id := range a.Files {
				files = append(files, map[string]string{"id": id})
			}
			raw, _ := json.Marshal(files)
			form := url.Values{"files": {string(raw)}, "channel_id": {a.Channel}, "initial_comment": {text}}
			if a.Thread != "" {
				form.Set("thread_ts", a.Thread)
			}
			if err := x.call(ctx, "files.completeUploadExternal", form, nil); err != nil {
				return nil, err
			}
			// Slack shares the files a moment later: find the message
			for try := 0; try < 10 && found == nil; try++ {
				if try > 0 {
					time.Sleep(time.Duration(try) * 200 * time.Millisecond)
				}
				if found, err = x.lookup(ctx, a.Channel, a.Thread, "", a.Files); err != nil {
					return nil, err
				}
			}
			if found == nil {
				return nil, connectors.Errorf(connectors.CodeUnavailable, "message.post: Slack has not shared the files yet; try again")
			}
		}
		var up struct {
			Message sMessage `json:"message"`
		}
		if err := x.call(ctx, "chat.update", url.Values{"channel": {a.Channel}, "ts": {found.TS}, "metadata": {metadata(a.Key)}}, &up); err != nil {
			return nil, err
		}
		m := *found
		m.Metadata = up.Message.Metadata
		if m.Metadata == nil {
			m.Metadata = &struct {
				EventType    string         `json:"event_type"`
				EventPayload map[string]any `json:"event_payload"`
			}{MetadataType, map[string]any{"key": a.Key}}
		}
		return convert(m, a.Channel, dir), nil
	}
	form := url.Values{"channel": {a.Channel}, "text": {text}, "metadata": {metadata(a.Key)}, "unfurl_links": {"false"}}
	if len(a.Actions) > 0 {
		blocks, err := blocksFor(text, a.Actions)
		if err != nil {
			return nil, err
		}
		form.Set("blocks", blocks)
	}
	if a.Thread != "" {
		form.Set("thread_ts", a.Thread)
	}
	var res struct {
		TS      string   `json:"ts"`
		Message sMessage `json:"message"`
	}
	if err := x.call(ctx, "chat.postMessage", form, &res); err != nil {
		return nil, err
	}
	m := res.Message
	if m.TS == "" {
		m.TS = res.TS
	}
	if m.ThreadTS == "" {
		m.ThreadTS = a.Thread
	}
	if m.key() == "" {
		m.Metadata = &struct {
			EventType    string         `json:"event_type"`
			EventPayload map[string]any `json:"event_payload"`
		}{MetadataType, map[string]any{"key": a.Key}}
	}
	out := convert(m, a.Channel, dir)
	if len(out.Actions) == 0 && len(a.Actions) > 0 {
		out.Actions = a.Actions
	}
	return out, nil
}

func (x *Session) edit(ctx adapter.Context, channel, id, text string) (any, error) {
	dir, err := x.directory(ctx)
	if err != nil {
		return nil, err
	}
	var res struct {
		Message sMessage `json:"message"`
	}
	if err := x.call(ctx, "chat.update", url.Values{"channel": {channel}, "ts": {id}, "text": {ToSlack(text)}}, &res); err != nil {
		return nil, err
	}
	m := res.Message
	if m.TS == "" {
		m.TS = id
	}
	if m.Edited == nil {
		m.Edited = &struct {
			TS string `json:"ts"`
		}{strconv.FormatFloat(float64(x.o.now().UnixNano())/1e9, 'f', 6, 64)}
	}
	return convert(m, channel, dir), nil
}

func (x *Session) upload(ctx adapter.Context, name, contentType, data string) (any, error) {
	body, err := base64.StdEncoding.DecodeString(data)
	if err != nil || name == "" || len(body) == 0 {
		return nil, connectors.Errorf(connectors.CodeInvalid, "file.upload needs a name and base64 content")
	}
	var u struct {
		UploadURL string `json:"upload_url"`
		FileID    string `json:"file_id"`
	}
	if err := x.call(ctx, "files.getUploadURLExternal", url.Values{"filename": {name}, "length": {strconv.Itoa(len(body))}}, &u); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.UploadURL, bytes.NewReader(body))
	if err != nil {
		return nil, connectors.Errorf(connectors.CodeInvalid, "file.upload: %v", err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	res, err := x.hc.Do(req)
	if err != nil {
		return nil, connectors.Errorf(connectors.CodeUnavailable, "file.upload: Slack could not be reached: %v", err)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1<<16))
	res.Body.Close()
	if res.StatusCode/100 != 2 {
		return nil, connectors.Errorf(connectors.CodeUnavailable, "file.upload: Slack refused the upload (%d)", res.StatusCode)
	}
	return messaging.File{ID: u.FileID, Name: name, Size: int64(len(body)), ContentType: contentType}, nil
}

// Text: Slack's mrkdwn to and from chat.messaging's Markdown.

var (
	slackToken = regexp.MustCompile(`<([^<>]+)>`)
	ourMention = regexp.MustCompile(`@([UW][A-Z0-9]{2,})\b`)
	mdLink     = regexp.MustCompile(`\[([^\]]+)\]\((https?://[^\s)]+)\)`)
)

// FromSlack turns Slack's text into Markdown: <@U1> is @U1, <#C1|name>
// #name, <url|text> [text](url), <!here> @here, then Slack's escapes, and
// :grin: (how Slack writes every emoji) 😁.
func FromSlack(s string) string {
	s = slackToken.ReplaceAllStringFunc(s, func(t string) string {
		in := t[1 : len(t)-1]
		target, label, _ := strings.Cut(in, "|")
		switch {
		case strings.HasPrefix(target, "@"):
			return "@" + target[1:]
		case strings.HasPrefix(target, "#"):
			if label != "" {
				return "#" + label
			}
			return target
		case strings.HasPrefix(target, "!"):
			name, _, _ := strings.Cut(target[1:], "^")
			return "@" + name
		case label != "":
			return "[" + label + "](" + target + ")"
		}
		return target
	})
	return messaging.ExpandShortcodes(strings.NewReplacer("&lt;", "<", "&gt;", ">", "&amp;", "&").Replace(s))
}

// ToSlack turns Markdown into Slack's text: escapes first, then @U1 as
// <@U1> and [text](url) as <url|text>.
func ToSlack(s string) string {
	s = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
	s = mdLink.ReplaceAllString(s, "<$2|$1>")
	return ourMention.ReplaceAllString(s, "<@$1>")
}

// Mentions are the member ids a Slack text mentions.
func Mentions(s string) []string {
	var out []string
	for _, m := range slackToken.FindAllStringSubmatch(s, -1) {
		target, _, _ := strings.Cut(m[1], "|")
		if strings.HasPrefix(target, "@") {
			out = append(out, target[1:])
		}
	}
	return out
}
