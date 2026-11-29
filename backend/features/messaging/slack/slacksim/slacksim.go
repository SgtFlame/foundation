// Package slacksim is a pretend Slack workspace over HTTP (forge 26g): the
// Web API methods the chat.slack type calls, with Slack's own shapes
// (form-encoded requests with a bot token, 200 answers carrying ok and
// error, 429 with Retry-After), and the Events API callbacks Slack would
// push, signed with the app's signing secret, sent to a hook URL. It
// stands in for Slack until the type is recorded against a real
// workspace.
package slacksim

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SgtFlame/foundation/backend/features/connectors/hooks/verify"
)

// The workspace's fixed ids.
const (
	Team    = "T0AXIOM"
	Bot     = "U0BOT"
	BotID   = "B0BOT"
	Dana    = "U0DANA"
	Lee     = "U0LEE"
	General = "C0GENERAL"
	Random  = "C0RANDOM"
	Secret  = "G0SECRET"
	DM      = "D0DANA"
)

// Options configure a workspace: Token the bot token it takes,
// SigningSecret what it signs callbacks with, Hook where it sends them
// ("" sends none, SetHook sets it later), Now its clock.
type Options struct {
	Token         string
	SigningSecret string
	Hook          string
	Now           func() time.Time
}

// User is a member.
type User struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	RealName string `json:"real_name"`
	IsBot    bool   `json:"is_bot"`
	Deleted  bool   `json:"deleted"`
	Profile  struct {
		Email       string `json:"email,omitempty"`
		DisplayName string `json:"display_name"`
	} `json:"profile"`
}

// Channel is a conversation.
type Channel struct {
	ID         string `json:"id"`
	Name       string `json:"name,omitempty"`
	IsChannel  bool   `json:"is_channel"`
	IsPrivate  bool   `json:"is_private"`
	IsIM       bool   `json:"is_im"`
	IsMPIM     bool   `json:"is_mpim"`
	IsArchived bool   `json:"is_archived"`
	User       string `json:"user,omitempty"`
	NumMembers int    `json:"num_members,omitempty"`
	Topic      struct {
		Value string `json:"value"`
	} `json:"topic"`
	members []string
}

// Reaction is one emoji's reactions.
type Reaction struct {
	Name  string   `json:"name"`
	Count int      `json:"count"`
	Users []string `json:"users"`
}

// File is a file.
type File struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Title    string `json:"title,omitempty"`
	Mimetype string `json:"mimetype,omitempty"`
	Size     int64  `json:"size"`
	URL      string `json:"url_private,omitempty"`
}

// Metadata is a message's metadata.
type Metadata struct {
	EventType    string         `json:"event_type"`
	EventPayload map[string]any `json:"event_payload"`
}

// Message is a message as the Web API gives it.
type Message struct {
	Type     string `json:"type"`
	Subtype  string `json:"subtype,omitempty"`
	TS       string `json:"ts"`
	ThreadTS string `json:"thread_ts,omitempty"`
	User     string `json:"user,omitempty"`
	BotID    string `json:"bot_id,omitempty"`
	Text     string `json:"text"`
	Edited   *struct {
		User string `json:"user"`
		TS   string `json:"ts"`
	} `json:"edited,omitempty"`
	ReplyCount int        `json:"reply_count,omitempty"`
	Reactions  []Reaction `json:"reactions,omitempty"`
	Files      []File     `json:"files,omitempty"`
	Metadata   *Metadata  `json:"metadata,omitempty"`
	// Blocks are a message's Block Kit blocks, kept as sent (26j-3d).
	Blocks  json.RawMessage `json:"blocks,omitempty"`
	channel string
}

// Server is the workspace.
type Server struct {
	o Options

	mu       sync.Mutex
	users    []*User
	channels []*Channel
	msgs     map[string][]*Message // by channel, oldest first
	files    map[string]*File
	uploads  map[string]*File // waiting to be completed
	tick     int64
	fails    map[string]failure
	events   int
	Calls    []string // the methods called, in order
	base     string
}

type failure struct {
	times      int
	err        string
	retryAfter int
}

// New is a workspace with #general and #random (everyone), #secret
// (private, Dana and the bot) and a direct message with Dana.
func New(o Options) *Server {
	s := &Server{o: o, msgs: map[string][]*Message{}, files: map[string]*File{}, uploads: map[string]*File{}, fails: map[string]failure{}}
	for _, u := range []struct {
		id, name, email string
		bot             bool
	}{
		{Bot, "Axiom", "", true}, {Dana, "Dana", "dana@example.test", false}, {Lee, "Lee", "lee@example.test", false},
	} {
		x := &User{ID: u.id, Name: strings.ToLower(u.name), RealName: u.name, IsBot: u.bot}
		x.Profile.Email = u.email
		x.Profile.DisplayName = u.name
		s.users = append(s.users, x)
	}
	all := []string{Bot, Dana, Lee}
	s.channels = []*Channel{
		{ID: General, Name: "general", IsChannel: true, members: all},
		{ID: Random, Name: "random", IsChannel: true, members: all},
		{ID: Secret, Name: "secret", IsChannel: true, IsPrivate: true, members: []string{Bot, Dana}},
		{ID: DM, IsIM: true, User: Dana, members: []string{Bot, Dana}},
	}
	return s
}

// SetBase is the server's own address, for upload URLs.
func (s *Server) SetBase(base string) { s.mu.Lock(); s.base = base; s.mu.Unlock() }

// SetHook sets where callbacks go.
func (s *Server) SetHook(url string) { s.mu.Lock(); s.o.Hook = url; s.mu.Unlock() }

func (s *Server) now() time.Time {
	if s.o.Now != nil {
		return s.o.Now()
	}
	return time.Now()
}

// nextTS is a new message timestamp, always after the last.
func (s *Server) nextTS() string {
	s.tick++
	base := s.now().Unix()
	return fmt.Sprintf("%d.%06d", base, s.tick)
}

// Fail makes the next times calls of method fail with error (Slack's
// error string, or "ratelimited" for a 429 with Retry-After seconds).
func (s *Server) Fail(method string, times int, err string, retryAfter int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fails[method] = failure{times: times, err: err, retryAfter: retryAfter}
}

func (s *Server) channel(id string) *Channel {
	for _, c := range s.channels {
		if c.ID == id {
			return c
		}
	}
	return nil
}

func (s *Server) user(id string) *User {
	for _, u := range s.users {
		if u.ID == id {
			return u
		}
	}
	return nil
}

func (s *Server) find(ch, ts string) *Message {
	for _, m := range s.msgs[ch] {
		if m.TS == ts {
			return m
		}
	}
	return nil
}

// ServeHTTP answers /api/<method> and /upload/<file id>.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if id, ok := strings.CutPrefix(r.URL.Path, "/upload/"); ok {
		s.upload(w, r, id)
		return
	}
	method, ok := strings.CutPrefix(r.URL.Path, "/api/")
	if !ok {
		http.NotFound(w, r)
		return
	}
	_ = r.ParseForm()
	s.mu.Lock()
	s.Calls = append(s.Calls, method)
	if f, ok := s.fails[method]; ok && f.times > 0 {
		f.times--
		s.fails[method] = f
		s.mu.Unlock()
		if f.err == "ratelimited" {
			w.Header().Set("Retry-After", strconv.Itoa(f.retryAfter))
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"ok":false,"error":"ratelimited"}`))
			return
		}
		reply(w, map[string]any{"ok": false, "error": f.err})
		return
	}
	s.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer "+s.o.Token {
		reply(w, map[string]any{"ok": false, "error": "invalid_auth"})
		return
	}
	var out map[string]any
	var hooks []map[string]any
	s.mu.Lock()
	out, hooks = s.method(method, r)
	s.mu.Unlock()
	if out == nil {
		out = map[string]any{"ok": false, "error": "unknown_method"}
	}
	reply(w, out)
	for _, e := range hooks {
		s.Push(e)
	}
}

func reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(v)
}

func errOf(e string) map[string]any { return map[string]any{"ok": false, "error": e} }

func okWith(kv ...any) map[string]any {
	out := map[string]any{"ok": true}
	for i := 0; i+1 < len(kv); i += 2 {
		out[kv[i].(string)] = kv[i+1]
	}
	return out
}

func (s *Server) member(c *Channel, u string) bool {
	for _, m := range c.members {
		if m == u {
			return true
		}
	}
	return false
}

func limitOf(r *http.Request, def int) int {
	if n, err := strconv.Atoi(r.Form.Get("limit")); err == nil && n > 0 {
		return n
	}
	return def
}

// method runs one Web API method under the lock, giving its answer and
// the events it raises.
func (s *Server) method(method string, r *http.Request) (map[string]any, []map[string]any) {
	f := r.Form
	switch method {
	case "auth.test":
		return okWith("user_id", Bot, "bot_id", BotID, "team_id", Team, "team", "Axiom", "user", "axiom"), nil
	case "users.info":
		u := s.user(f.Get("user"))
		if u == nil {
			return errOf("user_not_found"), nil
		}
		return okWith("user", u), nil
	case "users.list":
		return okWith("members", s.users, "response_metadata", map[string]any{"next_cursor": ""}), nil
	case "conversations.list":
		types := f.Get("types")
		var out []Channel
		for _, c := range s.channels {
			if !s.member(c, Bot) && (c.IsPrivate || c.IsIM) {
				continue
			}
			kind := "public_channel"
			switch {
			case c.IsIM:
				kind = "im"
			case c.IsMPIM:
				kind = "mpim"
			case c.IsPrivate:
				kind = "private_channel"
			}
			if types != "" && !strings.Contains(types, kind) {
				continue
			}
			x := *c
			if !c.IsIM {
				x.NumMembers = len(c.members)
			}
			out = append(out, x)
		}
		return okWith("channels", out, "response_metadata", map[string]any{"next_cursor": ""}), nil
	case "conversations.members":
		c := s.channel(f.Get("channel"))
		if c == nil {
			return errOf("channel_not_found"), nil
		}
		return okWith("members", c.members, "response_metadata", map[string]any{"next_cursor": ""}), nil
	case "conversations.history", "conversations.replies":
		c := s.channel(f.Get("channel"))
		if c == nil {
			return errOf("channel_not_found"), nil
		}
		if !s.member(c, Bot) {
			return errOf("not_in_channel"), nil
		}
		thread := f.Get("ts")
		var pick []*Message
		for _, m := range s.msgs[c.ID] {
			if method == "conversations.history" {
				if m.ThreadTS != "" && m.ThreadTS != m.TS {
					continue
				}
			} else if m.TS != thread && m.ThreadTS != thread {
				continue
			}
			parent := method == "conversations.replies" && m.TS == thread
			if o := f.Get("oldest"); o != "" && !parent && (tsLess(m.TS, o) || (m.TS == o && f.Get("inclusive") != "true" && f.Get("inclusive") != "1")) {
				continue
			}
			pick = append(pick, m)
		}
		if method == "conversations.replies" && s.find(c.ID, thread) == nil {
			return errOf("thread_not_found"), nil
		}
		meta := f.Get("include_all_metadata") == "true"
		out := []Message{}
		lim := limitOf(r, 100)
		if method == "conversations.history" { // newest first
			for i := len(pick) - 1; i >= 0 && len(out) < lim; i-- {
				out = append(out, s.view(pick[i], meta))
			}
		} else { // oldest first, the parent first
			for _, m := range pick {
				if len(out) < lim {
					out = append(out, s.view(m, meta))
				}
			}
		}
		return okWith("messages", out, "has_more", false, "response_metadata", map[string]any{"next_cursor": ""}), nil
	case "chat.postMessage":
		c := s.channel(f.Get("channel"))
		if c == nil {
			return errOf("channel_not_found"), nil
		}
		if !s.member(c, Bot) {
			return errOf("not_in_channel"), nil
		}
		m := &Message{Type: "message", TS: s.nextTS(), User: Bot, BotID: BotID, Text: f.Get("text"), channel: c.ID}
		if t := f.Get("thread_ts"); t != "" {
			p := s.find(c.ID, t)
			if p == nil {
				return errOf("thread_not_found"), nil
			}
			m.ThreadTS = t
			p.ThreadTS = p.TS
			p.ReplyCount++
		}
		if raw := f.Get("metadata"); raw != "" {
			var md Metadata
			if err := json.Unmarshal([]byte(raw), &md); err != nil {
				return errOf("invalid_metadata_format"), nil
			}
			m.Metadata = &md
		}
		if raw := f.Get("blocks"); raw != "" {
			var blocks []map[string]any
			if err := json.Unmarshal([]byte(raw), &blocks); err != nil || len(blocks) == 0 {
				return errOf("invalid_blocks"), nil
			}
			m.Blocks = json.RawMessage(raw)
		}
		s.msgs[c.ID] = append(s.msgs[c.ID], m)
		return okWith("channel", c.ID, "ts", m.TS, "message", s.view(m, true)), []map[string]any{s.posted(m)}
	case "conversations.join":
		c := s.channel(f.Get("channel"))
		if c == nil {
			return errOf("channel_not_found"), nil
		}
		if c.IsPrivate || c.IsIM || c.IsMPIM {
			return errOf("method_not_supported_for_channel_type"), nil
		}
		if s.member(c, Bot) {
			return okWith("channel", c, "warning", "already_in_channel"), nil
		}
		c.members = append(c.members, Bot)
		return okWith("channel", c), []map[string]any{{"type": "member_joined_channel", "user": Bot, "channel": c.ID, "channel_type": "C"}}
	case "conversations.open":
		u := s.user(f.Get("users"))
		if u == nil {
			return errOf("user_not_found"), nil
		}
		if u.IsBot {
			return errOf("cannot_dm_bot"), nil
		}
		for _, c := range s.channels {
			if c.IsIM && c.User == u.ID {
				return okWith("channel", map[string]any{"id": c.ID}), nil
			}
		}
		c := &Channel{ID: "D0" + strings.TrimPrefix(u.ID, "U0"), IsIM: true, User: u.ID, members: []string{Bot, u.ID}}
		s.channels = append(s.channels, c)
		return okWith("channel", map[string]any{"id": c.ID}), nil
	case "chat.update":
		c := s.channel(f.Get("channel"))
		if c == nil {
			return errOf("channel_not_found"), nil
		}
		m := s.find(c.ID, f.Get("ts"))
		if m == nil || m.Subtype == "tombstone" {
			return errOf("message_not_found"), nil
		}
		if m.User != Bot {
			return errOf("cant_update_message"), nil
		}
		if f.Has("text") {
			m.Text = f.Get("text")
			m.Edited = &struct {
				User string `json:"user"`
				TS   string `json:"ts"`
			}{Bot, s.nextTS()}
		}
		if raw := f.Get("metadata"); raw != "" {
			var md Metadata
			if err := json.Unmarshal([]byte(raw), &md); err == nil {
				m.Metadata = &md
			}
		}
		v := s.view(m, true)
		return okWith("channel", c.ID, "ts", m.TS, "text", m.Text, "message", v), []map[string]any{s.changed(m)}
	case "chat.delete":
		c := s.channel(f.Get("channel"))
		if c == nil {
			return errOf("channel_not_found"), nil
		}
		m := s.find(c.ID, f.Get("ts"))
		if m == nil || m.Subtype == "tombstone" {
			return errOf("message_not_found"), nil
		}
		if m.User != Bot {
			return errOf("cant_delete_message"), nil
		}
		return okWith("channel", c.ID, "ts", m.TS), []map[string]any{s.remove(m)}
	case "reactions.add", "reactions.remove":
		c := s.channel(f.Get("channel"))
		if c == nil {
			return errOf("channel_not_found"), nil
		}
		m := s.find(c.ID, f.Get("timestamp"))
		if m == nil {
			return errOf("message_not_found"), nil
		}
		changed, e := react(m, Bot, f.Get("name"), method == "reactions.add")
		if e != "" {
			return errOf(e), nil
		}
		if !changed {
			return okWith(), nil
		}
		return okWith(), []map[string]any{s.reacted(m, Bot, f.Get("name"), method == "reactions.add")}
	case "files.getUploadURLExternal":
		n, _ := strconv.ParseInt(f.Get("length"), 10, 64)
		if f.Get("filename") == "" || n <= 0 {
			return errOf("invalid_arguments"), nil
		}
		id := fmt.Sprintf("F%06d", len(s.files)+len(s.uploads)+1)
		s.uploads[id] = &File{ID: id, Name: f.Get("filename"), Size: n}
		return okWith("upload_url", s.base+"/upload/"+id, "file_id", id), nil
	case "files.completeUploadExternal":
		var list []struct {
			ID    string `json:"id"`
			Title string `json:"title"`
		}
		if err := json.Unmarshal([]byte(f.Get("files")), &list); err != nil || len(list) == 0 {
			return errOf("invalid_arguments"), nil
		}
		var done []File
		for _, x := range list {
			u, ok := s.uploads[x.ID]
			if !ok || u.URL == "" {
				if fl, ok := s.files[x.ID]; ok {
					done = append(done, *fl)
					continue
				}
				return errOf("file_not_found"), nil
			}
			u.Title = x.Title
			s.files[x.ID] = u
			delete(s.uploads, x.ID)
			done = append(done, *u)
		}
		var evs []map[string]any
		if ch := f.Get("channel_id"); ch != "" {
			c := s.channel(ch)
			if c == nil {
				return errOf("channel_not_found"), nil
			}
			m := &Message{Type: "message", Subtype: "file_share", TS: s.nextTS(), User: Bot, BotID: BotID, Text: f.Get("initial_comment"), Files: done, channel: c.ID}
			if t := f.Get("thread_ts"); t != "" {
				if p := s.find(c.ID, t); p != nil {
					m.ThreadTS = t
					p.ThreadTS = p.TS
					p.ReplyCount++
				}
			}
			s.msgs[c.ID] = append(s.msgs[c.ID], m)
			evs = append(evs, s.posted(m))
		}
		return okWith("files", done), evs
	}
	return nil, nil
}

func (s *Server) upload(w http.ResponseWriter, r *http.Request, id string) {
	body, _ := io.ReadAll(r.Body)
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.uploads[id]
	if !ok || int64(len(body)) != u.Size {
		http.Error(w, "bad upload", http.StatusBadRequest)
		return
	}
	u.Mimetype = r.Header.Get("Content-Type")
	u.URL = s.base + "/files/" + id
	_, _ = w.Write([]byte("OK - " + strconv.Itoa(len(body))))
}

// view is a message as a method gives it.
func (s *Server) view(m *Message, meta bool) Message {
	v := *m
	v.Reactions = append([]Reaction(nil), m.Reactions...)
	if !meta {
		v.Metadata = nil
	}
	if v.ReplyCount == 0 && v.ThreadTS == v.TS {
		v.ThreadTS = ""
	}
	if v.ThreadTS != "" && v.ThreadTS == v.TS && m.ReplyCount == 0 {
		v.ThreadTS = ""
	}
	return v
}

func react(m *Message, user, name string, add bool) (bool, string) {
	for i := range m.Reactions {
		r := &m.Reactions[i]
		if r.Name != name {
			continue
		}
		for j, u := range r.Users {
			if u == user {
				if add {
					return false, "already_reacted"
				}
				r.Users = append(r.Users[:j], r.Users[j+1:]...)
				r.Count--
				if r.Count == 0 {
					m.Reactions = append(m.Reactions[:i], m.Reactions[i+1:]...)
				}
				return true, ""
			}
		}
		if !add {
			return false, "no_reaction"
		}
		r.Users = append(r.Users, user)
		r.Count++
		return true, ""
	}
	if !add {
		return false, "no_reaction"
	}
	m.Reactions = append(m.Reactions, Reaction{Name: name, Count: 1, Users: []string{user}})
	return true, ""
}

// remove deletes a message: a thread's first message with replies stays
// as a tombstone, as Slack keeps it.
func (s *Server) remove(m *Message) map[string]any {
	ch := m.channel
	if m.ReplyCount > 0 && m.ThreadTS == m.TS {
		m.Subtype, m.Text, m.Files, m.Reactions, m.User, m.BotID, m.Metadata = "tombstone", "This message was deleted.", nil, nil, "USLACKBOT", "", nil
	} else {
		list := s.msgs[ch]
		for i, x := range list {
			if x == m {
				s.msgs[ch] = append(list[:i], list[i+1:]...)
				break
			}
		}
		if m.ThreadTS != "" && m.ThreadTS != m.TS {
			if p := s.find(ch, m.ThreadTS); p != nil {
				p.ReplyCount--
			}
		}
	}
	ev := map[string]any{"type": "message", "subtype": "message_deleted", "channel": ch, "deleted_ts": m.TS, "ts": s.nextTS(), "hidden": true,
		"previous_message": map[string]any{"type": "message", "ts": m.TS, "thread_ts": m.ThreadTS}}
	return ev
}

func (s *Server) posted(m *Message) map[string]any {
	ev := map[string]any{}
	raw, _ := json.Marshal(s.view(m, true))
	_ = json.Unmarshal(raw, &ev)
	ev["channel"] = m.channel
	ev["event_ts"] = m.TS
	ev["channel_type"] = "channel"
	return ev
}

func (s *Server) changed(m *Message) map[string]any {
	inner := map[string]any{}
	raw, _ := json.Marshal(s.view(m, true))
	_ = json.Unmarshal(raw, &inner)
	return map[string]any{"type": "message", "subtype": "message_changed", "channel": m.channel, "hidden": true, "ts": s.nextTS(), "message": inner}
}

func (s *Server) reacted(m *Message, user, name string, add bool) map[string]any {
	t := "reaction_removed"
	if add {
		t = "reaction_added"
	}
	return map[string]any{"type": t, "user": user, "reaction": name, "item_user": m.User, "event_ts": s.nextTS(),
		"item": map[string]any{"type": "message", "channel": m.channel, "ts": m.TS}}
}

// Push sends one event to the hook as an event_callback, signed.
func (s *Server) Push(event map[string]any) {
	s.mu.Lock()
	hook, secret := s.o.Hook, s.o.SigningSecret
	s.events++
	id := fmt.Sprintf("Ev%08d", s.events)
	s.mu.Unlock()
	if hook == "" {
		return
	}
	body := Envelope(id, event, s.now())
	_ = Deliver(hook, secret, body, s.now())
}

// Envelope is an Events API event_callback around one event.
func Envelope(id string, event map[string]any, at time.Time) []byte {
	raw, _ := json.Marshal(map[string]any{"token": "verification-token-unused", "team_id": Team, "api_app_id": "A0AXIOM", "type": "event_callback",
		"event_id": id, "event_time": at.Unix(), "event": event,
		"authorizations": []map[string]any{{"team_id": Team, "user_id": Bot, "is_bot": true, "is_enterprise_install": false}}})
	return raw
}

// Deliver posts a body to a hook signed as Slack signs it.
func Deliver(hook, secret string, body []byte, at time.Time) error {
	req, err := http.NewRequest(http.MethodPost, hook, bytes.NewReader(body))
	if err != nil {
		return err
	}
	for k, v := range verify.Sign(verify.Slack, secret, body, at) {
		req.Header[k] = v
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 {
		b, _ := io.ReadAll(res.Body)
		return fmt.Errorf("the hook answered %d: %s", res.StatusCode, b)
	}
	return nil
}

// Interaction is the form-encoded block_actions request Slack sends to
// the interactivity URL when user presses a button (26j-3d).
func Interaction(user, channel string, m Message, actionID string, at time.Time) []byte {
	var blockID string
	var blocks []struct {
		BlockID  string `json:"block_id"`
		Elements []struct {
			ActionID string `json:"action_id"`
		} `json:"elements"`
	}
	_ = json.Unmarshal(m.Blocks, &blocks)
	for _, b := range blocks {
		for _, e := range b.Elements {
			if e.ActionID == actionID {
				blockID = b.BlockID
			}
		}
	}
	ts := fmt.Sprintf("%d.%06d", at.Unix(), at.Nanosecond()/1000)
	payload, _ := json.Marshal(map[string]any{"type": "block_actions", "trigger_id": "13345224609.738474920.8088930838d88f008e0", "api_app_id": "A0AXIOM",
		"team": map[string]any{"id": Team}, "user": map[string]any{"id": user, "username": strings.ToLower(user), "team_id": Team},
		"container": map[string]any{"type": "message", "message_ts": m.TS, "channel_id": channel, "is_ephemeral": false},
		"channel":   map[string]any{"id": channel}, "message": m,
		"actions": []map[string]any{{"type": "button", "action_id": actionID, "block_id": blockID, "value": actionID, "action_ts": ts}}})
	return []byte(url.Values{"payload": {string(payload)}}.Encode())
}

// Press presses one of the bot's buttons as user, sending the interaction
// to the hook, signed; it gives what the hook answered.
func (s *Server) Press(user, channel, ts, actionID string) error {
	s.mu.Lock()
	m := s.find(channel, ts)
	hook, secret := s.o.Hook, s.o.SigningSecret
	var v Message
	if m != nil {
		v = s.view(m, true)
	}
	s.mu.Unlock()
	if m == nil {
		return fmt.Errorf("there is no message %s in %s", ts, channel)
	}
	body := Interaction(user, channel, v, actionID, s.now())
	req, err := http.NewRequest(http.MethodPost, hook, bytes.NewReader(body))
	if err != nil {
		return err
	}
	for k, vs := range verify.Sign(verify.Slack, secret, body, s.now()) {
		req.Header[k] = vs
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 {
		b, _ := io.ReadAll(res.Body)
		return fmt.Errorf("the hook answered %d: %s", res.StatusCode, b)
	}
	return nil
}

// Someone outside the app (Dana, Lee) acting in a channel, as at Slack.

// Post posts as user, in thread when given, and pushes message.
func (s *Server) Post(user, channel, text, thread string) string {
	s.mu.Lock()
	m := &Message{Type: "message", TS: s.nextTS(), User: user, Text: text, channel: channel}
	if thread != "" {
		if p := s.find(channel, thread); p != nil {
			m.ThreadTS = thread
			p.ThreadTS = p.TS
			p.ReplyCount++
		}
	}
	s.msgs[channel] = append(s.msgs[channel], m)
	ev := s.posted(m)
	s.mu.Unlock()
	s.Push(ev)
	return m.TS
}

// Edit changes a message's text as its author.
func (s *Server) Edit(channel, ts, text string) {
	s.mu.Lock()
	m := s.find(channel, ts)
	if m == nil {
		s.mu.Unlock()
		return
	}
	m.Text = text
	m.Edited = &struct {
		User string `json:"user"`
		TS   string `json:"ts"`
	}{m.User, s.nextTS()}
	ev := s.changed(m)
	s.mu.Unlock()
	s.Push(ev)
}

// Delete deletes a message as its author.
func (s *Server) Delete(channel, ts string) {
	s.mu.Lock()
	m := s.find(channel, ts)
	if m == nil {
		s.mu.Unlock()
		return
	}
	ev := s.remove(m)
	s.mu.Unlock()
	s.Push(ev)
}

// React adds or takes back user's reaction.
func (s *Server) React(user, channel, ts, name string, add bool) {
	s.mu.Lock()
	m := s.find(channel, ts)
	if m == nil {
		s.mu.Unlock()
		return
	}
	changed, _ := react(m, user, name, add)
	var ev map[string]any
	if changed {
		ev = s.reacted(m, user, name, add)
	}
	s.mu.Unlock()
	if ev != nil {
		s.Push(ev)
	}
}

// Messages are a channel's messages as Slack holds them, oldest first,
// replies included.
func (s *Server) Messages(channel string) []Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Message
	for _, m := range s.msgs[channel] {
		out = append(out, s.view(m, true))
	}
	return out
}

// tsLess orders Slack timestamps.
func tsLess(a, b string) bool {
	as, af, _ := strings.Cut(a, ".")
	bs, bf, _ := strings.Cut(b, ".")
	if len(as) != len(bs) {
		return len(as) < len(bs)
	}
	if as != bs {
		return as < bs
	}
	return af < bf
}

// Sorted is for tests: the channel ids, sorted.
func (s *Server) Sorted() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var ids []string
	for _, c := range s.channels {
		ids = append(ids, c.ID)
	}
	sort.Strings(ids)
	return ids
}
