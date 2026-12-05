// Package discord is the chat.discord connector type (forge 26h):
// chat.messaging@1 on a Discord bot in one guild, its REST API for the
// operations and its Gateway, held by the leased event source (07c), for
// the events.
//
//   - channels.list: the guild's text channels (a channel @everyone may
//     not view is private); members.list: the guild's members (the
//     GUILD_MEMBERS intent); a bot sees no direct messages here.
//   - messages.list: a channel's messages oldest first; a thread is the
//     channel Discord makes from its first message, whose id it shares,
//     so a reply's thread is that message's id. The cursor is a
//     messaging.DigestCursor read again from its oldest message (after
//     its id less one), so edits, reactions and deletions since show.
//   - message.post: our key is the message's nonce with enforce_nonce, so
//     a retry within Discord's few minutes gives the message the first
//     made; the Gateway's MESSAGE_CREATE gives the nonce back as the key.
//     A key longer than Discord's 25 characters is sent as a hash of it.
//     A reply starts the thread from its first message when there is none.
//   - Files: file.upload asks Discord for an upload URL
//     (/channels/{id}/attachments) and puts the bytes there; the post
//     attaches it by its uploaded file name, the file's id here.
//   - Reactions: emoji names (thumbsup) as Discord's Unicode emoji and
//     back; a custom emoji is name:id.
//   - Text: <@id> mentions as @id, both ways.
//   - Forums (forge 26k-4a, forum.go): a forum channel's topics are its
//     threads' first messages, the thread's name the subject and its
//     applied tags the tags by name; posting a topic makes the thread.
//   - Rate limits: every route's bucket is followed from the
//     X-RateLimit headers; an exhausted bucket waits when its reset is
//     close, else, and on a 429, is rateLimited with its retry_after.
//   - Events (Watch, gateway.go): Identify with the guild, guild message,
//     reaction and message content intents, heartbeats, and Resume with
//     the session and sequence kept as the cursor, so a dropped
//     connection loses nothing and a lost session identifies again.
//   - The bot (bot.go, forge 26j-3d): bot.install is the invite link with
//     the least permissions the bot needs; channel.join checks its role
//     may view the channel (bots join nothing); dm.send opens the direct
//     message channel and posts by nonce; posts with actions carry an
//     action row of buttons, read back as actions; a press arrives over
//     the Gateway as INTERACTION_CREATE, acknowledged and raised as
//     actionChosen; a message whose mentions hold the bot has
//     botMentioned.
package discord

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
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
	"github.com/SgtFlame/foundation/backend/features/messaging"
)

// TypeID is the connector type.
const TypeID = "chat.discord"

// BaseURL is Discord's REST API.
const BaseURL = "https://discord.com/api/v10"

// CursorAge is how long a messages.list cursor is good for.
const CursorAge = 7 * 24 * time.Hour

// SettingsSchema is chat.discord's settings.
const SettingsSchema = `{"type":"object","properties":{
  "botToken":{"type":"secret","title":"Bot token","description":"The Discord application's bot token (Developer Portal › Bot › Reset Token), with the Message Content and Server Members intents turned on"},
  "guild":{"type":"string","title":"Server id","description":"The id of the Discord server (guild) the bot was added to (right-click the server › Copy Server ID)"}},
  "required":["botToken","guild"]}`

// Type is chat.discord.
func Type() connectors.Type {
	return connectors.Type{
		ID: TypeID, Contracts: []string{messaging.ContractRef}, Source: connectors.SourceBuiltin, Settings: json.RawMessage(SettingsSchema),
		Meta: connectors.Meta{Title: "Discord", Description: "A Discord server as the Axiom bot, with its bot token: implements chat.messaging@1 with the server's text channels and forum channels (each post a topic with its subject and tags) and members, messages of a channel or thread and the changes since a cursor, keyed posts, edits and deletes of the bot's own messages, reactions and file uploads. Events come over Discord's Gateway, held by one process at a time and resumed after a drop without losing any, so a Nexus channel bridged to a Discord channel follows it within seconds. As a bot it gives its invite link, checks which channels it may see, sends direct messages, posts buttons and raises each press, and flags messages that mention it.", Tags: []string{"chat", "messaging", "discord", "bridge"}},
	}
}

// Settings are what a connection resolves to.
type Settings struct {
	BotToken string `json:"botToken"`
	Guild    string `json:"guild"`
}

// Options are for tests: HTTP the client, Base the REST API's address
// (BaseURL when empty), Gateway the Gateway's URL (asked of /gateway/bot
// when empty), Now the clock, MaxWait the longest an exhausted bucket is
// waited for (2 s when zero).
type Options struct {
	HTTP    *http.Client
	Base    string
	Gateway string
	Now     func() time.Time
	MaxWait time.Duration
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

func (o Options) maxWait() time.Duration {
	if o.MaxWait > 0 {
		return o.MaxWait
	}
	return 2 * time.Second
}

// Impl is the adapter implementation.
func Impl(o Options) adapter.Impl {
	return adapter.Impl{Type: TypeID,
		Open: func(ctx adapter.Context, conn adapter.Connection) (adapter.Session, error) {
			return Open(conn, o)
		},
	}
}

// Open opens a connection's session.
func Open(conn adapter.Connection, o Options) (*Session, error) {
	var st Settings
	if len(conn.Settings) > 0 {
		if err := json.Unmarshal(conn.Settings, &st); err != nil {
			return nil, connectors.Errorf(connectors.CodeInvalid, "the connection's settings are not valid: %v", err)
		}
	}
	if st.BotToken == "" || st.Guild == "" {
		return nil, connectors.Errorf(connectors.CodeAuth, "the connection needs the bot token and the server id")
	}
	hc := &http.Client{Timeout: 30 * time.Second}
	if o.HTTP != nil {
		hc = o.HTTP
	}
	return &Session{o: o, conn: conn.ID, base: o.base(), token: st.BotToken, guild: st.Guild, hc: hc, buckets: map[string]*bucket{}, routes: map[string]string{}, threads: map[string]string{}, info: map[string]dChannel{}}, nil
}

// Session is one connection's bot.
type Session struct {
	o     Options
	conn  string
	base  string
	token string
	guild string
	hc    *http.Client

	mu      sync.Mutex
	self    string
	names   map[string]string // member id → name
	buckets map[string]*bucket
	routes  map[string]string   // route → bucket id
	threads map[string]string   // thread id → its parent channel
	info    map[string]dChannel // forums and forum threads as last read (forge 26k-4a)
}

type bucket struct {
	remaining int
	reset     time.Time
}

func (x *Session) Close() error { return nil }

// routeOf is a request's route, ids as {id} but the first (Discord's
// major parameter), for its bucket.
func routeOf(method, path string) string {
	parts := strings.Split(path, "/")
	major := true
	for i, p := range parts {
		if _, err := strconv.ParseUint(p, 10, 64); err == nil && len(p) > 10 {
			if major && i > 0 && (parts[i-1] == "channels" || parts[i-1] == "guilds") {
				major = false
				continue
			}
			parts[i] = "{id}"
		}
	}
	return method + " " + strings.Join(parts, "/")
}

// derr is Discord's error body.
type derr struct {
	Code       int     `json:"code"`
	Message    string  `json:"message"`
	RetryAfter float64 `json:"retry_after"`
}

// do sends a REST request (body marshalled when not nil) and decodes a
// 2xx answer into out.
func (x *Session) do(ctx adapter.Context, method, path string, body, out any) error {
	rt := routeOf(method, path)
	now := x.o.now()
	x.mu.Lock()
	b := x.buckets[x.routes[rt]]
	x.mu.Unlock()
	if b != nil && b.remaining <= 0 && b.reset.After(now) {
		wait := b.reset.Sub(now)
		if wait > x.o.maxWait() {
			return &connectors.Error{Code: connectors.CodeRateLimited, Message: method + " " + path + ": Discord's rate limit for this route is used up", RetryAfterMs: wait.Milliseconds() + 1}
		}
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return connectors.Errorf(connectors.CodeUnavailable, "%s %s: %v", method, path, ctx.Err())
		}
	}
	var rd io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, x.base+path, rd)
	if err != nil {
		return connectors.Errorf(connectors.CodeInvalid, "%s %s: %v", method, path, err)
	}
	req.Header.Set("Authorization", "Bot "+x.token)
	req.Header.Set("User-Agent", "DiscordBot (https://axiom.invalid, 1)")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := x.hc.Do(req)
	if err != nil {
		return connectors.Errorf(connectors.CodeUnavailable, "%s %s: Discord could not be reached: %v", method, path, err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 16<<20))
	if err != nil {
		return connectors.Errorf(connectors.CodeUnavailable, "%s %s: Discord could not be reached: %v", method, path, err)
	}
	x.track(rt, res.Header, now)
	if res.StatusCode/100 == 2 {
		if out != nil && len(raw) > 0 {
			if err := json.Unmarshal(raw, out); err != nil {
				return connectors.Errorf(connectors.CodeUnavailable, "%s %s: Discord's answer is not readable: %v", method, path, err)
			}
		}
		return nil
	}
	var e derr
	_ = json.Unmarshal(raw, &e)
	msg := method + " " + path + ": Discord answered " + strconv.Itoa(res.StatusCode)
	if e.Message != "" {
		msg += ": " + e.Message
	}
	if e.Code != 0 {
		msg += " (" + strconv.Itoa(e.Code) + ")"
	}
	switch {
	case res.StatusCode == http.StatusTooManyRequests:
		ms := int64(e.RetryAfter * 1000)
		if ms <= 0 {
			ms = 1000
		}
		return &connectors.Error{Code: connectors.CodeRateLimited, Message: msg, RetryAfterMs: ms}
	case res.StatusCode == http.StatusUnauthorized:
		return connectors.Errorf(connectors.CodeAuth, "%s", msg)
	case res.StatusCode == http.StatusNotFound:
		return connectors.Errorf(connectors.CodeNotFound, "%s", msg)
	case res.StatusCode == http.StatusForbidden && e.Code == 50001:
		return connectors.Errorf(connectors.CodeAuth, "%s (the bot cannot see this channel)", msg)
	case res.StatusCode >= 500:
		return connectors.Errorf(connectors.CodeUnavailable, "%s", msg)
	}
	return connectors.Errorf(connectors.CodeInvalid, "%s", msg)
}

// track follows a route's bucket from the X-RateLimit headers.
func (x *Session) track(rt string, h http.Header, now time.Time) {
	id := h.Get("X-RateLimit-Bucket")
	if id == "" {
		return
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	x.routes[rt] = id
	b := x.buckets[id]
	if b == nil {
		b = &bucket{remaining: 1}
		x.buckets[id] = b
	}
	if n, err := strconv.Atoi(h.Get("X-RateLimit-Remaining")); err == nil {
		b.remaining = n
	} else {
		b.remaining = 0
	}
	if f, err := strconv.ParseFloat(h.Get("X-RateLimit-Reset-After"), 64); err == nil {
		b.reset = now.Add(time.Duration(f * float64(time.Second)))
	}
}

// Call runs one chat.messaging operation.
func (x *Session) Call(ctx adapter.Context, op string, args json.RawMessage) (json.RawMessage, error) {
	var out any
	var err error
	switch op {
	case "check":
		if _, err = x.whoami(ctx); err == nil {
			_, err = x.channels(ctx)
		}
		out = map[string]bool{"ok": true}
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
		var a struct {
			Channel, ID, Text string
			Subject           *string
		}
		if err = decode(args, &a); err == nil {
			out, err = x.edit(ctx, a.Channel, a.ID, a.Text, a.Subject)
		}
	case "message.delete":
		var a struct{ Channel, ID string }
		if err = decode(args, &a); err == nil {
			err = x.do(ctx, http.MethodDelete, "/channels/"+x.where(ctx, a.Channel, a.ID)+"/messages/"+a.ID, nil, nil)
			deleted := err == nil
			if e := connectors.AsError(err); e != nil && e.Code == connectors.CodeNotFound && strings.Contains(e.Message, "(10008)") {
				err = nil
			}
			out = map[string]bool{"deleted": deleted}
		}
	case "reaction.add", "reaction.remove":
		var a struct{ Channel, ID, Emoji string }
		if err = decode(args, &a); err == nil {
			method := http.MethodPut
			if op == "reaction.remove" {
				method = http.MethodDelete
			}
			err = x.do(ctx, method, "/channels/"+x.where(ctx, a.Channel, a.ID)+"/messages/"+a.ID+"/reactions/"+url.PathEscape(EmojiOf(a.Emoji))+"/@me", nil, nil)
			out = map[string]bool{"ok": true}
		}
	case "file.upload":
		var a struct{ Channel, Name, ContentType, Data string }
		if err = decode(args, &a); err == nil {
			out, err = x.upload(ctx, a.Channel, a.Name, a.ContentType, a.Data)
		}
	case "bot.install":
		out, err = x.install(ctx)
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

func (x *Session) whoami(ctx adapter.Context) (string, error) {
	x.mu.Lock()
	self := x.self
	x.mu.Unlock()
	if self != "" {
		return self, nil
	}
	var u dUser
	if err := x.do(ctx, http.MethodGet, "/users/@me", nil, &u); err != nil {
		return "", err
	}
	x.mu.Lock()
	x.self = u.ID
	x.mu.Unlock()
	return u.ID, nil
}

type dUser struct {
	ID         string `json:"id"`
	Username   string `json:"username"`
	GlobalName string `json:"global_name"`
	Bot        bool   `json:"bot"`
	Avatar     string `json:"avatar"`
}

// picture is the user's avatar on Discord's CDN, none when they have none.
func (u dUser) picture() string {
	if u.Avatar == "" || u.ID == "" {
		return ""
	}
	return "https://cdn.discordapp.com/avatars/" + u.ID + "/" + u.Avatar + ".png?size=64"
}

func (u dUser) name() string {
	if u.GlobalName != "" {
		return u.GlobalName
	}
	return u.Username
}

type dChannel struct {
	ID       string `json:"id"`
	Type     int    `json:"type"`
	Name     string `json:"name"`
	Topic    string `json:"topic"`
	ParentID string `json:"parent_id"`
	GuildID  string `json:"guild_id"`
	// A forum's tags, and a forum thread's applied tags (ids), owner and
	// message count (forge 26k-4a).
	AvailableTags []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"available_tags"`
	AppliedTags  []string  `json:"applied_tags"`
	OwnerID      string    `json:"owner_id"`
	MessageCount int       `json:"message_count"`
	Message      *dMessage `json:"message"`
	Perms        []struct {
		ID   string `json:"id"`
		Type int    `json:"type"`
		Deny string `json:"deny"`
	} `json:"permission_overwrites"`
}

// viewChannel is Discord's VIEW_CHANNEL permission bit.
const viewChannel = 1 << 10

func (c dChannel) private(guild string) bool {
	for _, p := range c.Perms {
		if p.ID == guild && p.Type == 0 {
			if n, err := strconv.ParseUint(p.Deny, 10, 64); err == nil && n&viewChannel != 0 {
				return true
			}
		}
	}
	return false
}

// textChannel is a channel type that holds messages: text (0) and
// announcement (5).
func textChannel(t int) bool { return t == 0 || t == 5 }

func (x *Session) channels(ctx adapter.Context) ([]messaging.Channel, error) {
	var cs []dChannel
	if err := x.do(ctx, http.MethodGet, "/guilds/"+x.guild+"/channels", nil, &cs); err != nil {
		return nil, err
	}
	out := []messaging.Channel{}
	for _, c := range cs {
		if !textChannel(c.Type) && c.Type != forumType {
			continue
		}
		kind := messaging.KindChannel
		if c.private(x.guild) {
			kind = messaging.KindPrivate
		}
		mc := messaging.Channel{ID: c.ID, Name: c.Name, Kind: kind, Topic: c.Topic}
		if c.Type == forumType {
			x.remember(c)
			mc.Style = messaging.StyleForum
			for _, t := range c.AvailableTags {
				mc.Tags = append(mc.Tags, t.Name)
			}
		}
		out = append(out, mc)
	}
	return out, nil
}

// directory is the guild's members by id, read once per session.
func (x *Session) directory(ctx adapter.Context) (map[string]string, []messaging.Member, error) {
	var page []struct {
		User dUser   `json:"user"`
		Nick *string `json:"nick"`
	}
	if err := x.do(ctx, http.MethodGet, "/guilds/"+x.guild+"/members?limit=1000", nil, &page); err != nil {
		return nil, nil, err
	}
	names := map[string]string{}
	var out []messaging.Member
	for _, m := range page {
		n := m.User.name()
		if m.Nick != nil && *m.Nick != "" {
			n = *m.Nick
		}
		names[m.User.ID] = n
		out = append(out, messaging.Member{ID: m.User.ID, Name: n, Bot: m.User.Bot})
	}
	x.mu.Lock()
	x.names = names
	x.mu.Unlock()
	return names, out, nil
}

func (x *Session) members(ctx adapter.Context, channel string) ([]messaging.Member, error) {
	if channel != "" {
		if err := x.do(ctx, http.MethodGet, "/channels/"+channel, nil, nil); err != nil {
			return nil, err
		}
	}
	_, ms, err := x.directory(ctx)
	if ms == nil {
		ms = []messaging.Member{}
	}
	return ms, err
}

// dMessage is a message as REST and the Gateway give it.
type dMessage struct {
	ID              string  `json:"id"`
	Type            int     `json:"type"`
	ChannelID       string  `json:"channel_id"`
	GuildID         string  `json:"guild_id"`
	Author          dUser   `json:"author"`
	Content         string  `json:"content"`
	Timestamp       string  `json:"timestamp"`
	EditedTimestamp *string `json:"edited_timestamp"`
	Nonce           any     `json:"nonce"`
	Member          *struct {
		Nick *string `json:"nick"`
	} `json:"member"`
	Attachments []struct {
		ID          string `json:"id"`
		Filename    string `json:"filename"`
		Size        int64  `json:"size"`
		ContentType string `json:"content_type"`
		URL         string `json:"url"`
	} `json:"attachments"`
	Reactions []struct {
		Count int  `json:"count"`
		Me    bool `json:"me"`
		Emoji struct {
			ID   *string `json:"id"`
			Name string  `json:"name"`
		} `json:"emoji"`
	} `json:"reactions"`
	Thread *dChannel `json:"thread"`
	// Mentions are the users it mentions, and Components its buttons
	// (forge 26j-3d).
	Mentions   []dUser      `json:"mentions"`
	Components []dComponent `json:"components"`
}

// parentOf is the channel a thread belongs to ("" for a channel), from
// the session's map or asked of Discord.
func (x *Session) parentOf(ctx adapter.Context, channel string) string {
	x.mu.Lock()
	p, ok := x.threads[channel]
	x.mu.Unlock()
	if ok {
		return p
	}
	var c dChannel
	if err := x.do(ctx, http.MethodGet, "/channels/"+channel, nil, &c); err != nil {
		return ""
	}
	p = ""
	if c.Type == 10 || c.Type == 11 || c.Type == 12 {
		p = c.ParentID
	}
	x.mu.Lock()
	x.threads[channel] = p
	x.mu.Unlock()
	return p
}

// where is the Discord channel holding message id given in channel: the
// thread a reply sits in, which the contract's caller names only by the
// parent channel. A message id is looked for in the channel first.
func (x *Session) where(ctx adapter.Context, channel, id string) string {
	// a forum topic's first message is in the thread it shares an id with
	if _, ok := x.forum(ctx, channel); ok {
		if th, ok := x.chanInfo(ctx, id); ok && th.ParentID == channel {
			return id
		}
	}
	if err := x.do(ctx, http.MethodGet, "/channels/"+channel+"/messages/"+id, nil, nil); err == nil {
		return channel
	}
	x.mu.Lock()
	var threads []string
	for th, p := range x.threads {
		if p == channel {
			threads = append(threads, th)
		}
	}
	x.mu.Unlock()
	for _, th := range threads {
		if err := x.do(ctx, http.MethodGet, "/channels/"+th+"/messages/"+id, nil, nil); err == nil {
			return th
		}
	}
	return channel
}

// convert is a Discord message as chat.messaging carries it: a message in
// a thread is in the thread's channel with the thread as its thread.
func (x *Session) convert(ctx adapter.Context, m dMessage) messaging.Message {
	ch, thread := m.ChannelID, ""
	if p := x.parentOf(ctx, m.ChannelID); p != "" {
		ch, thread = p, m.ChannelID
	}
	out := x.convertIn(m, ch, thread)
	x.shape(ctx, &out)
	return out
}

func (x *Session) convertIn(m dMessage, ch, thread string) messaging.Message {
	out := messaging.Message{ID: m.ID, Channel: ch, Thread: thread, Text: FromDiscord(m.Content), Posted: m.Timestamp}
	if s, ok := m.Nonce.(string); ok {
		out.Key = s
	}
	if m.EditedTimestamp != nil {
		out.Edited = *m.EditedTimestamp
	}
	out.Author = messaging.Author{ID: m.Author.ID, Name: m.Author.name(), Bot: m.Author.Bot, Avatar: m.Author.picture()}
	if m.Member != nil && m.Member.Nick != nil && *m.Member.Nick != "" {
		out.Author.Name = *m.Member.Nick
	}
	x.mu.Lock()
	if n, ok := x.names[m.Author.ID]; ok && n != "" {
		out.Author.Name = n
	}
	x.mu.Unlock()
	out.Mentions = Mentions(m.Content)
	x.mu.Lock()
	self := x.self
	x.mu.Unlock()
	for _, u := range m.Mentions {
		if self != "" && u.ID == self {
			out.BotMentioned = true
		}
	}
	out.Actions = actionsOf(m.Components)
	for _, a := range m.Attachments {
		out.Files = append(out.Files, messaging.File{ID: a.ID, Name: a.Filename, Size: a.Size, ContentType: a.ContentType, URL: a.URL})
	}
	for _, r := range m.Reactions {
		name := NameOf(r.Emoji.Name)
		if r.Emoji.ID != nil {
			name = r.Emoji.Name + ":" + *r.Emoji.ID
		}
		out.Reactions = append(out.Reactions, messaging.Reaction{Emoji: name, Count: r.Count})
	}
	if m.Thread != nil {
		x.mu.Lock()
		x.threads[m.Thread.ID] = ch
		x.mu.Unlock()
	}
	return out
}

type listArgs struct {
	Channel string `json:"channel"`
	Thread  string `json:"thread"`
	Since   string `json:"since"`
	Limit   int    `json:"limit"`
}

// shown is a message type a list shows: default (0) and reply (19); not
// the thread created (18) or thread starter (21) notices.
func shown(t int) bool { return t == 0 || t == 19 || t == 20 }

// read reads a channel's messages from oldest (inclusive; "" for the
// latest limit), oldest first.
func (x *Session) read(ctx adapter.Context, channel, oldest string, limit int) ([]dMessage, error) {
	var all []dMessage
	if oldest == "" {
		if err := x.do(ctx, http.MethodGet, "/channels/"+channel+"/messages?limit="+strconv.Itoa(limit), nil, &all); err != nil {
			return nil, err
		}
		reverse(all)
	} else {
		n, err := strconv.ParseUint(oldest, 10, 64)
		if err != nil || n == 0 {
			return nil, connectors.Errorf(connectors.CodeInvalid, "%s: the cursor is not one this connection gave", messaging.CodeCursorExpired)
		}
		after := strconv.FormatUint(n-1, 10)
		for pages := 0; pages < 10; pages++ {
			var page []dMessage
			if err := x.do(ctx, http.MethodGet, "/channels/"+channel+"/messages?limit=100&after="+after, nil, &page); err != nil {
				return nil, err
			}
			reverse(page)
			all = append(all, page...)
			if len(page) < 100 {
				break
			}
			after = page[len(page)-1].ID
		}
	}
	out := all[:0]
	for _, m := range all {
		if shown(m.Type) {
			out = append(out, m)
		}
	}
	return out, nil
}

func reverse(ms []dMessage) {
	for i, j := 0, len(ms)-1; i < j; i, j = i+1, j-1 {
		ms[i], ms[j] = ms[j], ms[i]
	}
}

func (x *Session) list(ctx adapter.Context, a listArgs) (any, error) {
	if a.Channel == "" {
		return nil, connectors.Errorf(connectors.CodeInvalid, "messages.list needs a channel")
	}
	limit := a.Limit
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	if _, _, err := x.directory(ctx); err != nil {
		return nil, err
	}
	_, _ = x.whoami(ctx) // for botMentioned
	src, thread := a.Channel, ""
	f, isForum := x.forum(ctx, a.Channel)
	if isForum && a.Thread == "" {
		return x.forumList(ctx, f, a, limit)
	}
	if a.Thread != "" {
		src, thread = a.Thread, a.Thread
		x.mu.Lock()
		x.threads[a.Thread] = a.Channel
		x.mu.Unlock()
		// a thread that was never started has no replies
		if err := x.do(ctx, http.MethodGet, "/channels/"+a.Thread, nil, nil); err != nil {
			if e := connectors.AsError(err); e != nil && e.Code == connectors.CodeNotFound {
				if err := x.do(ctx, http.MethodGet, "/channels/"+a.Channel, nil, nil); err != nil {
					return nil, err
				}
				return map[string]any{"messages": []messaging.Message{}, "cursor": messaging.NewDigestCursor(x.o.now(), a.Thread, nil)}, nil
			}
			return nil, err
		}
	}
	conv := func(ms []dMessage) []messaging.Message {
		out := make([]messaging.Message, 0, len(ms))
		for _, m := range ms {
			if isForum && m.ID == thread {
				continue // the topic itself, not one of its replies
			}
			out = append(out, x.convertIn(m, a.Channel, thread))
		}
		return out
	}
	now := x.o.now()
	if a.Since == "" {
		ms, err := x.read(ctx, src, "", limit)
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
	oldest := c.Oldest
	if oldest == "" {
		oldest = "1"
	}
	ms, err := x.read(ctx, src, oldest, limit)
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
	next := c.Oldest
	if len(window) > 0 && len(window) < len(msgs) {
		next = window[0].ID
	}
	return map[string]any{"messages": changed, "deleted": deleted, "cursor": messaging.NewDigestCursor(now, next, window)}, nil
}

type postArgs struct {
	Channel string   `json:"channel"`
	Key     string   `json:"key"`
	Text    string   `json:"text"`
	Thread  string   `json:"thread"`
	Files   []string `json:"files"`
	// Actions are buttons, posted as an action row (26j-3d).
	Actions []messaging.Action `json:"actions"`
	// Subject and Tags start a forum topic (forge 26k-4a).
	Subject string   `json:"subject"`
	Tags    []string `json:"tags"`
}

// Nonce is the nonce a key is sent as: the key itself up to Discord's 25
// characters, else a hash of it.
func Nonce(key string) string {
	if len(key) <= 25 {
		return key
	}
	sum := sha256.Sum256([]byte(key))
	return "h" + hex.EncodeToString(sum[:12])
}

func (x *Session) post(ctx adapter.Context, a postArgs) (any, error) {
	if a.Channel == "" || a.Key == "" {
		return nil, connectors.Errorf(connectors.CodeInvalid, "message.post needs a channel and a key")
	}
	if _, _, err := x.directory(ctx); err != nil {
		return nil, err
	}
	if f, ok := x.forum(ctx, a.Channel); ok && a.Thread == "" {
		return x.postTopic(ctx, f, a)
	}
	target := a.Channel
	if a.Thread != "" {
		target = a.Thread
		if err := x.do(ctx, http.MethodGet, "/channels/"+a.Thread, nil, nil); err != nil {
			if e := connectors.AsError(err); e == nil || e.Code != connectors.CodeNotFound {
				return nil, err
			}
			name := "Thread"
			var first dMessage
			if err := x.do(ctx, http.MethodGet, "/channels/"+a.Channel+"/messages/"+a.Thread, nil, &first); err != nil {
				return nil, err
			}
			if t := strings.TrimSpace(first.Content); t != "" {
				name = t
				if len([]rune(name)) > 90 {
					name = string([]rune(name)[:90])
				}
			}
			if err := x.do(ctx, http.MethodPost, "/channels/"+a.Channel+"/messages/"+a.Thread+"/threads", map[string]any{"name": name, "auto_archive_duration": 10080}, nil); err != nil {
				if e := connectors.AsError(err); e == nil || !strings.Contains(e.Message, "(160004)") {
					return nil, err
				}
			}
		}
		x.mu.Lock()
		x.threads[a.Thread] = a.Channel
		x.mu.Unlock()
	}
	body := map[string]any{"content": ToDiscord(a.Text), "nonce": Nonce(a.Key), "enforce_nonce": true, "allowed_mentions": map[string]any{"parse": []string{"users"}}}
	if len(a.Files) > 0 {
		var atts []map[string]any
		for i, f := range a.Files {
			name := f[strings.LastIndex(f, "/")+1:]
			atts = append(atts, map[string]any{"id": i, "filename": name, "uploaded_filename": f})
		}
		body["attachments"] = atts
	}
	if len(a.Actions) > 0 {
		row, err := componentsFor(a.Actions)
		if err != nil {
			return nil, err
		}
		body["components"] = row
	}
	var m dMessage
	if err := x.do(ctx, http.MethodPost, "/channels/"+target+"/messages", body, &m); err != nil {
		return nil, err
	}
	out := x.convertIn(m, a.Channel, a.Thread)
	out.Key = a.Key
	if len(out.Actions) == 0 && len(a.Actions) > 0 {
		out.Actions = a.Actions
	}
	// Files keep the ids file.upload gave them, in the order posted
	for i := range out.Files {
		if i < len(a.Files) {
			out.Files[i].ID = a.Files[i]
		}
	}
	return out, nil
}

func (x *Session) upload(ctx adapter.Context, channel, name, contentType, data string) (any, error) {
	body, err := base64.StdEncoding.DecodeString(data)
	if err != nil || name == "" || len(body) == 0 || channel == "" {
		return nil, connectors.Errorf(connectors.CodeInvalid, "file.upload needs a channel, a name and base64 content")
	}
	var res struct {
		Attachments []struct {
			UploadURL      string `json:"upload_url"`
			UploadFilename string `json:"upload_filename"`
		} `json:"attachments"`
	}
	if err := x.do(ctx, http.MethodPost, "/channels/"+channel+"/attachments", map[string]any{"files": []map[string]any{{"id": "0", "filename": name, "file_size": len(body)}}}, &res); err != nil {
		return nil, err
	}
	if len(res.Attachments) != 1 {
		return nil, connectors.Errorf(connectors.CodeUnavailable, "file.upload: Discord gave no upload URL")
	}
	up := res.Attachments[0]
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, up.UploadURL, bytes.NewReader(body))
	if err != nil {
		return nil, connectors.Errorf(connectors.CodeInvalid, "file.upload: %v", err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	r, err := x.hc.Do(req)
	if err != nil {
		return nil, connectors.Errorf(connectors.CodeUnavailable, "file.upload: Discord could not be reached: %v", err)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, 1<<16))
	r.Body.Close()
	if r.StatusCode/100 != 2 {
		return nil, connectors.Errorf(connectors.CodeUnavailable, "file.upload: Discord refused the upload (%d)", r.StatusCode)
	}
	return messaging.File{ID: up.UploadFilename, Name: name, Size: int64(len(body)), ContentType: contentType}, nil
}

// Text and emoji.

var (
	discordMention = regexp.MustCompile(`<@!?(\d+)>`)
	ourMention     = regexp.MustCompile(`@(\d{15,21})\b`)
)

// FromDiscord turns Discord's text into Markdown: <@id> is @id.
func FromDiscord(s string) string { return discordMention.ReplaceAllString(s, "@$1") }

// ToDiscord turns Markdown into Discord's text: @id is <@id>.
func ToDiscord(s string) string { return ourMention.ReplaceAllString(s, "<@$1>") }

// Mentions are the user ids a Discord text mentions.
func Mentions(s string) []string {
	var out []string
	for _, m := range discordMention.FindAllStringSubmatch(s, -1) {
		out = append(out, m[1])
	}
	return out
}

// EmojiOf is the emoji Discord takes for a name: Unicode for a known
// name, name:id for a custom one, else as given.
func EmojiOf(name string) string { return messaging.EmojiOf(name) }

// NameOf is the name of a Unicode emoji Discord gave, or the emoji itself.
func NameOf(emoji string) string { return messaging.NameOf(emoji) }
