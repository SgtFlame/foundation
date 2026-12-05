// Package discordsim is a pretend Discord guild (forge 26h): the REST
// routes the chat.discord type calls, with Discord's shapes (snowflake
// ids, a Bot authorization, errors as {code, message} with an HTTP
// status, 429 with retry_after and the X-RateLimit headers), and the
// Gateway as a websocket (Hello, Identify, READY, heartbeats, dispatches
// with sequence numbers, Resume replaying what a dropped connection
// missed, Invalid Session). Tests drop connections and count how many
// are open at once. It stands in for Discord until the type is recorded
// against a real guild.
package discordsim

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// The guild's fixed ids.
const (
	Guild   = "1100000000000000001"
	Bot     = "1100000000000000010"
	Dana    = "1100000000000000011"
	Lee     = "1100000000000000012"
	General = "1100000000000000100"
	Random  = "1100000000000000101"
	Secret  = "1100000000000000102"
	// Staff is a channel the bot's role may not view (26j-3d).
	Staff = "1100000000000000103"
	// Forum is a forum channel (type 15) with the tags biology and maths
	// (forge 26k-4a).
	Forum = "1100000000000000104"
	// TagBiology and TagMaths are Forum's tags' ids.
	TagBiology = "1400000000000000001"
	TagMaths   = "1400000000000000002"
)

// Tag is a forum's tag.
type Tag struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Options configure a guild: Token the bot token it takes, Heartbeat the
// interval Hello asks for (40 s when zero).
type Options struct {
	Token     string
	Heartbeat time.Duration
}

// User is a user.
type User struct {
	ID         string `json:"id"`
	Username   string `json:"username"`
	GlobalName string `json:"global_name,omitempty"`
	Bot        bool   `json:"bot,omitempty"`
}

// Channel is a guild channel or a thread.
type Channel struct {
	ID       string      `json:"id"`
	Type     int         `json:"type"` // 0 text, 11 public thread, 15 forum
	GuildID  string      `json:"guild_id"`
	Name     string      `json:"name"`
	Topic    string      `json:"topic,omitempty"`
	ParentID string      `json:"parent_id,omitempty"`
	Perms    []Overwrite `json:"permission_overwrites"`
	// A forum's tags, and a forum thread's applied tags (ids), owner and
	// message count (its starter left out).
	AvailableTags []Tag    `json:"available_tags,omitempty"`
	AppliedTags   []string `json:"applied_tags,omitempty"`
	OwnerID       string   `json:"owner_id,omitempty"`
	MessageCount  int      `json:"message_count,omitempty"`
}

// Overwrite is a channel permission overwrite.
type Overwrite struct {
	ID    string `json:"id"`
	Type  int    `json:"type"`
	Allow string `json:"allow"`
	Deny  string `json:"deny"`
}

// Reaction is one emoji's reactions.
type Reaction struct {
	Count int            `json:"count"`
	Me    bool           `json:"me"`
	Emoji map[string]any `json:"emoji"`
	users map[string]bool
}

// Attachment is a message's file.
type Attachment struct {
	ID          string `json:"id"`
	Filename    string `json:"filename"`
	Size        int64  `json:"size"`
	ContentType string `json:"content_type,omitempty"`
	URL         string `json:"url"`
}

// Message is a message as REST gives it.
type Message struct {
	ID              string       `json:"id"`
	Type            int          `json:"type"` // 0 default, 19 reply, 21 thread starter
	ChannelID       string       `json:"channel_id"`
	GuildID         string       `json:"guild_id,omitempty"`
	Author          User         `json:"author"`
	Content         string       `json:"content"`
	Timestamp       string       `json:"timestamp"`
	EditedTimestamp *string      `json:"edited_timestamp"`
	Mentions        []User       `json:"mentions"`
	Attachments     []Attachment `json:"attachments"`
	Reactions       []Reaction   `json:"reactions,omitempty"`
	Nonce           string       `json:"nonce,omitempty"`
	Thread          *Channel     `json:"thread,omitempty"`
	// Components are its buttons, kept as sent (26j-3d).
	Components json.RawMessage `json:"components,omitempty"`
}

// Server is the guild.
type Server struct {
	o Options

	mu       sync.Mutex
	base     string
	ids      uint64
	users    []User
	channels []*Channel
	msgs     map[string][]*Message // by channel or thread, oldest first
	nonces   map[string]string     // channel|nonce → message id
	uploads  map[string]int64      // upload filename → size, waiting
	uploaded map[string]Attachment
	// Acks are the interactions answered, by id (26j-3d).
	Acks   map[string]int
	fails  map[string]failure
	limits map[string]int // route → remaining before a 429

	// The Gateway
	seq      int
	log      []dispatch
	sessions map[string]bool // resumable
	conns    map[*websocket.Conn]context.CancelFunc
	wakers   []chan struct{}
	open     int
	MaxOpen  int // the most connections open at once
	Idents   int // Identify count
	Resumes  int // successful Resume count
}

type failure struct {
	times  int
	status int
	code   int
}

type dispatch struct {
	S int             `json:"s"`
	T string          `json:"t"`
	D json.RawMessage `json:"d"`
}

// New is a guild with #general and #random (everyone) and #secret
// (everyone but Lee, by an overwrite).
func New(o Options) *Server {
	s := &Server{o: o, ids: 1300000000000000000, msgs: map[string][]*Message{}, nonces: map[string]string{}, uploads: map[string]int64{}, uploaded: map[string]Attachment{},
		fails: map[string]failure{}, limits: map[string]int{}, Acks: map[string]int{}, sessions: map[string]bool{}, conns: map[*websocket.Conn]context.CancelFunc{}}
	s.users = []User{{ID: Bot, Username: "axiom", GlobalName: "Axiom", Bot: true}, {ID: Dana, Username: "dana", GlobalName: "Dana"}, {ID: Lee, Username: "lee", GlobalName: "Lee"}}
	s.channels = []*Channel{
		{ID: General, Type: 0, GuildID: Guild, Name: "general", Perms: []Overwrite{}},
		{ID: Random, Type: 0, GuildID: Guild, Name: "random", Perms: []Overwrite{}},
		{ID: Secret, Type: 0, GuildID: Guild, Name: "secret", Perms: []Overwrite{{ID: Guild, Type: 0, Allow: "0", Deny: "1024"}, {ID: Dana, Type: 1, Allow: "1024", Deny: "0"}, {ID: Bot, Type: 1, Allow: "1024", Deny: "0"}}},
		{ID: Staff, Type: 0, GuildID: Guild, Name: "staff", Perms: []Overwrite{{ID: Guild, Type: 0, Allow: "0", Deny: "1024"}, {ID: Dana, Type: 1, Allow: "1024", Deny: "0"}}},
		{ID: Forum, Type: 15, GuildID: Guild, Name: "questions", Perms: []Overwrite{}, AvailableTags: []Tag{{ID: TagBiology, Name: "biology"}, {ID: TagMaths, Name: "maths"}}},
	}
	return s
}

// SetBase is the server's own address (http://…), for the Gateway's and
// uploads' URLs.
func (s *Server) SetBase(base string) { s.mu.Lock(); s.base = base; s.mu.Unlock() }

func (s *Server) newID() string {
	s.ids++
	return strconv.FormatUint(s.ids, 10)
}

// Fail makes the next times requests of a route ("POST /channels/{id}/messages"
// with the ids as {id}) answer status with Discord's code (429 carries
// retry_after 1.5 s).
func (s *Server) Fail(route string, times, status, code int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fails[route] = failure{times: times, status: status, code: code}
}

// Limit gives a route's bucket n requests before it is exhausted
// (X-RateLimit-Remaining counts down; the next is a 429).
func (s *Server) Limit(route string, n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.limits[route] = n
}

func (s *Server) user(id string) User {
	for _, u := range s.users {
		if u.ID == id {
			return u
		}
	}
	return User{ID: id, Username: id}
}

func (s *Server) channel(id string) *Channel {
	for _, c := range s.channels {
		if c.ID == id {
			return c
		}
	}
	return nil
}

func (s *Server) find(ch, id string) *Message {
	for _, m := range s.msgs[ch] {
		if m.ID == id {
			return m
		}
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func discordErr(w http.ResponseWriter, status, code int, msg string) {
	writeJSON(w, status, map[string]any{"code": code, "message": msg})
}

// route is the request's route with snowflakes as {id}, its rate limit
// bucket key.
func route(method, path string) string {
	parts := strings.Split(path, "/")
	for i, p := range parts {
		if _, err := strconv.ParseUint(p, 10, 64); err == nil && len(p) > 10 {
			parts[i] = "{id}"
		}
	}
	return method + " " + strings.Join(parts, "/")
}

// ServeHTTP answers /api/v10/…, /gateway and /upload/….
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == "/gateway":
		s.gateway(w, r)
		return
	case strings.HasPrefix(r.URL.Path, "/upload/"):
		s.upload(w, r, strings.TrimPrefix(r.URL.Path, "/upload/"))
		return
	}
	path, ok := strings.CutPrefix(r.URL.Path, "/api/v10")
	if !ok {
		http.NotFound(w, r)
		return
	}
	rt := route(r.Method, path)
	s.mu.Lock()
	if f, ok := s.fails[rt]; ok && f.times > 0 {
		f.times--
		s.fails[rt] = f
		s.mu.Unlock()
		if f.status == http.StatusTooManyRequests {
			w.Header().Set("Retry-After", "2")
			writeJSON(w, 429, map[string]any{"message": "You are being rate limited.", "retry_after": 1.5, "global": false})
			return
		}
		discordErr(w, f.status, f.code, "failure asked by the test")
		return
	}
	if n, ok := s.limits[rt]; ok {
		w.Header().Set("X-RateLimit-Bucket", "b-"+strings.ReplaceAll(rt, " ", "_"))
		w.Header().Set("X-RateLimit-Reset-After", "5.000")
		if n <= 0 {
			s.mu.Unlock()
			writeJSON(w, 429, map[string]any{"message": "You are being rate limited.", "retry_after": 5.0, "global": false})
			return
		}
		s.limits[rt] = n - 1
		w.Header().Set("X-RateLimit-Remaining", strconv.Itoa(n-1))
	}
	s.mu.Unlock()
	if r.Header.Get("Authorization") != "Bot "+s.o.Token {
		discordErr(w, 401, 0, "401: Unauthorized")
		return
	}
	var body map[string]any
	if r.Body != nil {
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
	}
	s.mu.Lock()
	status, out, events := s.rest(r, path, body)
	s.mu.Unlock()
	if status == 0 {
		discordErr(w, 404, 0, "404: Not Found")
	} else if status == http.StatusNoContent {
		w.WriteHeader(http.StatusNoContent)
	} else {
		writeJSON(w, status, out)
	}
	for _, e := range events {
		s.Dispatch(e.t, e.d)
	}
}

type event struct {
	t string
	d any
}

func (s *Server) view(m *Message) Message {
	v := *m
	v.Reactions = nil
	for _, r := range m.Reactions {
		v.Reactions = append(v.Reactions, Reaction{Count: r.Count, Me: r.users[Bot], Emoji: r.Emoji})
	}
	v.Nonce = ""
	return v
}

func (s *Server) rest(r *http.Request, path string, body map[string]any) (int, any, []event) {
	seg := strings.Split(strings.Trim(path, "/"), "/")
	str := func(k string) string { v, _ := body[k].(string); return v }
	switch {
	case r.Method == "GET" && path == "/users/@me":
		return 200, s.user(Bot), nil
	case r.Method == "GET" && path == "/applications/@me":
		return 200, map[string]any{"id": Bot, "name": "Axiom", "bot_public": true}, nil
	case r.Method == "POST" && path == "/users/@me/channels":
		to := str("recipient_id")
		u := s.user(to)
		if to == "" || u.Username == to { // not a user of the guild

			return 400, map[string]any{"code": 50035, "message": "Invalid Form Body"}, nil
		}
		if u.Bot {
			return 400, map[string]any{"code": 50007, "message": "Cannot send messages to this user"}, nil
		}
		id := "12" + to[2:]
		c := s.channel(id)
		if c == nil {
			c = &Channel{ID: id, Type: 1, Perms: []Overwrite{}}
			s.channels = append(s.channels, c)
		}
		return 200, map[string]any{"id": c.ID, "type": 1, "recipients": []User{u}}, nil
	case r.Method == "POST" && len(seg) == 4 && seg[0] == "interactions" && seg[3] == "callback":
		s.Acks[seg[1]]++
		return http.StatusNoContent, nil, nil
	case r.Method == "GET" && path == "/gateway/bot":
		return 200, map[string]any{"url": strings.Replace(s.base, "http", "ws", 1) + "/gateway", "shards": 1}, nil
	case r.Method == "GET" && len(seg) == 3 && seg[0] == "guilds" && seg[2] == "channels":
		var out []Channel
		for _, c := range s.channels {
			if c.Type == 0 || c.Type == 15 {
				out = append(out, *c)
			}
		}
		return 200, out, nil
	case r.Method == "GET" && len(seg) == 4 && seg[0] == "guilds" && seg[2] == "threads" && seg[3] == "active":
		out := []Channel{}
		for _, c := range s.channels {
			if c.Type == 11 {
				out = append(out, *c)
			}
		}
		return 200, map[string]any{"threads": out, "members": []any{}}, nil
	case r.Method == "GET" && len(seg) == 3 && seg[0] == "guilds" && seg[2] == "members":
		var out []map[string]any
		for _, u := range s.users {
			out = append(out, map[string]any{"user": u, "nick": nil})
		}
		return 200, out, nil
	case len(seg) >= 2 && seg[0] == "channels":
		c := s.channel(seg[1])
		if c == nil {
			return 404, map[string]any{"code": 10003, "message": "Unknown Channel"}, nil
		}
		if c.ID == Staff {
			return 403, map[string]any{"code": 50001, "message": "Missing Access"}, nil
		}
		if len(seg) == 2 && r.Method == "GET" {
			return 200, c, nil
		}
		if len(seg) == 2 && r.Method == "PATCH" && c.Type == 11 {
			if c.OwnerID != Bot {
				return 403, map[string]any{"code": 50013, "message": "Missing Permissions"}, nil
			}
			if n := str("name"); n != "" {
				c.Name = n
			}
			if tags, ok := body["applied_tags"].([]any); ok {
				c.AppliedTags = nil
				for _, t := range tags {
					if id, _ := t.(string); id != "" {
						c.AppliedTags = append(c.AppliedTags, id)
					}
				}
			}
			return 200, c, []event{{"THREAD_UPDATE", *c}}
		}
		if len(seg) == 5 && seg[2] == "threads" && seg[3] == "archived" && seg[4] == "public" && r.Method == "GET" {
			return 200, map[string]any{"threads": []Channel{}, "members": []any{}, "has_more": false}, nil
		}
		if len(seg) == 3 && seg[2] == "threads" && r.Method == "POST" && c.Type == 15 {
			msg, _ := body["message"].(map[string]any)
			content, _ := msg["content"].(string)
			name := str("name")
			if name == "" || strings.TrimSpace(content) == "" {
				return 400, map[string]any{"code": 50035, "message": "Invalid Form Body"}, nil
			}
			var applied []string
			if tags, ok := body["applied_tags"].([]any); ok {
				for _, t := range tags {
					id, _ := t.(string)
					found := false
					for _, at := range c.AvailableTags {
						found = found || at.ID == id
					}
					if !found {
						return 400, map[string]any{"code": 50035, "message": "Invalid Form Body (applied_tags)"}, nil
					}
					applied = append(applied, id)
				}
			}
			th, starter := s.topic(c, Bot, name, content, applied)
			out := map[string]any{}
			raw, _ := json.Marshal(*th)
			_ = json.Unmarshal(raw, &out)
			out["message"] = s.view(starter)
			return 201, out, []event{{"THREAD_CREATE", *th}, {"MESSAGE_CREATE", s.view(starter)}}
		}
		if len(seg) == 3 && seg[2] == "attachments" && r.Method == "POST" {
			files, _ := body["files"].([]any)
			var out []map[string]any
			for _, f := range files {
				fm, _ := f.(map[string]any)
				name, _ := fm["filename"].(string)
				size, _ := fm["file_size"].(float64)
				up := fmt.Sprintf("u%s/%s", s.newID(), name)
				s.uploads[up] = int64(size)
				out = append(out, map[string]any{"id": fm["id"], "upload_url": s.base + "/upload/" + up, "upload_filename": up})
			}
			return 200, map[string]any{"attachments": out}, nil
		}
		if len(seg) == 3 && seg[2] == "messages" {
			if r.Method == "GET" {
				return s.listMessages(c.ID, r)
			}
			if r.Method == "POST" {
				return s.post(c, body)
			}
		}
		if len(seg) >= 4 && seg[2] == "messages" {
			m := s.find(c.ID, seg[3])
			if m == nil {
				return 404, map[string]any{"code": 10008, "message": "Unknown Message"}, nil
			}
			switch {
			case len(seg) == 4 && r.Method == "GET":
				return 200, s.view(m), nil
			case len(seg) == 4 && r.Method == "PATCH":
				if m.Author.ID != Bot {
					return 403, map[string]any{"code": 50005, "message": "Cannot edit a message authored by another user"}, nil
				}
				m.Content = str("content")
				ts := time.Now().UTC().Format(time.RFC3339Nano)
				m.EditedTimestamp = &ts
				return 200, s.view(m), []event{{"MESSAGE_UPDATE", s.view(m)}}
			case len(seg) == 4 && r.Method == "DELETE":
				if m.Author.ID != Bot {
					return 403, map[string]any{"code": 50013, "message": "Missing Permissions"}, nil
				}
				return http.StatusNoContent, nil, []event{s.remove(c.ID, m)}
			case len(seg) == 5 && seg[4] == "threads" && r.Method == "POST":
				if s.channel(m.ID) != nil {
					return 400, map[string]any{"code": 160004, "message": "A thread has already been created for this message"}, nil
				}
				th := &Channel{ID: m.ID, Type: 11, GuildID: Guild, Name: str("name"), ParentID: c.ID, Perms: []Overwrite{}}
				s.channels = append(s.channels, th)
				m.Thread = th
				return 201, th, []event{{"THREAD_CREATE", th}}
			case len(seg) == 7 && seg[4] == "reactions" && seg[6] == "@me":
				name := seg[5] // the path is decoded already
				ev, changed := react(m, Bot, name, r.Method == "PUT")
				if !changed {
					return http.StatusNoContent, nil, nil
				}
				ev.d.(map[string]any)["channel_id"] = c.ID
				return http.StatusNoContent, nil, []event{ev}
			}
		}
	}
	return 0, nil, nil
}

func (s *Server) listMessages(ch string, r *http.Request) (int, any, []event) {
	q := r.URL.Query()
	limit := 50
	if n, err := strconv.Atoi(q.Get("limit")); err == nil && n > 0 && n <= 100 {
		limit = n
	}
	var pick []*Message
	after, _ := strconv.ParseUint(q.Get("after"), 10, 64)
	for _, m := range s.msgs[ch] {
		id, _ := strconv.ParseUint(m.ID, 10, 64)
		if q.Get("after") != "" && id <= after {
			continue
		}
		pick = append(pick, m)
	}
	out := []Message{}
	if q.Get("after") != "" { // the oldest after it, newest first
		if len(pick) > limit {
			pick = pick[:limit]
		}
	} else if len(pick) > limit {
		pick = pick[len(pick)-limit:]
	}
	for i := len(pick) - 1; i >= 0; i-- {
		out = append(out, s.view(pick[i]))
	}
	return 200, out, nil
}

func (s *Server) post(c *Channel, body map[string]any) (int, any, []event) {
	nonce, _ := body["nonce"].(string)
	if nonce != "" {
		if id, ok := s.nonces[c.ID+"|"+nonce]; ok && body["enforce_nonce"] == true {
			if m := s.find(c.ID, id); m != nil {
				return 200, s.view(m), nil
			}
		}
	}
	content, _ := body["content"].(string)
	m := &Message{ID: s.newID(), ChannelID: c.ID, GuildID: Guild, Author: s.user(Bot), Content: content, Timestamp: time.Now().UTC().Format(time.RFC3339Nano), Mentions: []User{}, Attachments: []Attachment{}, Nonce: nonce}
	if c.Type == 11 {
		m.Type = 0
		c.MessageCount++
	}
	if c.Type == 1 {
		m.GuildID = ""
	}
	if comps, ok := body["components"]; ok {
		m.Components, _ = json.Marshal(comps)
	}
	if atts, ok := body["attachments"].([]any); ok {
		for _, a := range atts {
			am, _ := a.(map[string]any)
			up, _ := am["uploaded_filename"].(string)
			at, ok := s.uploaded[up]
			if !ok {
				return 400, map[string]any{"code": 50035, "message": "Invalid Form Body"}, nil
			}
			at.ID = s.newID()
			m.Attachments = append(m.Attachments, at)
		}
	}
	for _, u := range s.users {
		if strings.Contains(content, "<@"+u.ID+">") {
			m.Mentions = append(m.Mentions, u)
		}
	}
	if nonce != "" {
		s.nonces[c.ID+"|"+nonce] = m.ID
	}
	s.msgs[c.ID] = append(s.msgs[c.ID], m)
	created := s.view(m)
	created.Nonce = nonce
	return 200, s.view(m), []event{{"MESSAGE_CREATE", created}}
}

func (s *Server) upload(w http.ResponseWriter, r *http.Request, name string) {
	body, _ := io.ReadAll(r.Body)
	s.mu.Lock()
	defer s.mu.Unlock()
	size, ok := s.uploads[name]
	if !ok || int64(len(body)) != size || r.Method != http.MethodPut {
		http.Error(w, "bad upload", http.StatusBadRequest)
		return
	}
	delete(s.uploads, name)
	file := name[strings.Index(name, "/")+1:]
	s.uploaded[name] = Attachment{Filename: file, Size: size, ContentType: r.Header.Get("Content-Type"), URL: s.base + "/attachments/" + name}
	w.WriteHeader(http.StatusOK)
}

func react(m *Message, user, name string, add bool) (event, bool) {
	for i := range m.Reactions {
		r := &m.Reactions[i]
		if r.Emoji["name"] != name {
			continue
		}
		if add == r.users[user] {
			return event{}, false
		}
		if add {
			r.users[user] = true
			r.Count++
		} else {
			delete(r.users, user)
			r.Count--
			if r.Count == 0 {
				m.Reactions = append(m.Reactions[:i], m.Reactions[i+1:]...)
			}
		}
		return reactionEvent(m, user, name, add), true
	}
	if !add {
		return event{}, false
	}
	m.Reactions = append(m.Reactions, Reaction{Count: 1, Emoji: map[string]any{"id": nil, "name": name}, users: map[string]bool{user: true}})
	return reactionEvent(m, user, name, add), true
}

func reactionEvent(m *Message, user, name string, add bool) event {
	t := "MESSAGE_REACTION_REMOVE"
	if add {
		t = "MESSAGE_REACTION_ADD"
	}
	return event{t, map[string]any{"user_id": user, "channel_id": m.ChannelID, "message_id": m.ID, "guild_id": Guild, "emoji": map[string]any{"id": nil, "name": name}}}
}

func (s *Server) remove(ch string, m *Message) event {
	list := s.msgs[ch]
	for i, x := range list {
		if x == m {
			s.msgs[ch] = append(list[:i], list[i+1:]...)
			break
		}
	}
	return event{"MESSAGE_DELETE", map[string]any{"id": m.ID, "channel_id": ch, "guild_id": Guild}}
}

// topic makes a forum thread with its starter message, whose id is the
// thread's; under s.mu.
func (s *Server) topic(forum *Channel, user, name, content string, tags []string) (*Channel, *Message) {
	id := s.newID()
	th := &Channel{ID: id, Type: 11, GuildID: Guild, Name: name, ParentID: forum.ID, Perms: []Overwrite{}, AppliedTags: tags, OwnerID: user}
	s.channels = append(s.channels, th)
	m := &Message{ID: id, ChannelID: id, GuildID: Guild, Author: s.user(user), Content: content, Timestamp: time.Now().UTC().Format(time.RFC3339Nano), Mentions: []User{}, Attachments: []Attachment{}}
	s.msgs[id] = append(s.msgs[id], m)
	return th, m
}

// Someone else acting in the guild, as at Discord.

// PostTopic starts a forum topic as user, its tags by name, dispatching
// THREAD_CREATE and MESSAGE_CREATE (forge 26k-4a); it gives the topic's
// id, its thread's and its starter message's.
func (s *Server) PostTopic(user, forum, name, content string, tags ...string) string {
	s.mu.Lock()
	f := s.channel(forum)
	var ids []string
	for _, t := range tags {
		for _, at := range f.AvailableTags {
			if at.Name == t {
				ids = append(ids, at.ID)
			}
		}
	}
	th, m := s.topic(f, user, name, content, ids)
	evs := []event{{"THREAD_CREATE", *th}, {"MESSAGE_CREATE", s.view(m)}}
	s.mu.Unlock()
	for _, e := range evs {
		s.Dispatch(e.t, e.d)
	}
	return th.ID
}

// Thread is a thread's channel as it stands.
func (s *Server) Thread(id string) Channel {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c := s.channel(id); c != nil {
		return *c
	}
	return Channel{}
}

// Post posts as user in a channel (or a thread: a thread is made from the
// message thread names when it has none) and dispatches MESSAGE_CREATE.
func (s *Server) Post(user, channel, content, thread string) string {
	s.mu.Lock()
	var evs []event
	ch := channel
	if thread != "" {
		if s.channel(thread) == nil {
			if p := s.find(channel, thread); p != nil {
				th := &Channel{ID: thread, Type: 11, GuildID: Guild, Name: "thread", ParentID: channel, Perms: []Overwrite{}}
				s.channels = append(s.channels, th)
				p.Thread = th
				evs = append(evs, event{"THREAD_CREATE", th})
			}
		}
		ch = thread
		if th := s.channel(thread); th != nil {
			th.MessageCount++
		}
	}
	m := &Message{ID: s.newID(), ChannelID: ch, GuildID: Guild, Author: s.user(user), Content: content, Timestamp: time.Now().UTC().Format(time.RFC3339Nano), Mentions: []User{}, Attachments: []Attachment{}}
	for _, u := range s.users {
		if strings.Contains(content, "<@"+u.ID+">") {
			m.Mentions = append(m.Mentions, u)
		}
	}
	s.msgs[ch] = append(s.msgs[ch], m)
	evs = append(evs, event{"MESSAGE_CREATE", s.view(m)})
	s.mu.Unlock()
	for _, e := range evs {
		s.Dispatch(e.t, e.d)
	}
	return m.ID
}

// Press presses one of the bot's buttons (a custom_id) on a message as
// user, dispatching INTERACTION_CREATE (26j-3d); it gives the
// interaction's id, whose answer Acks counts.
func (s *Server) Press(user, channel, id, customID string) string {
	s.mu.Lock()
	m := s.find(channel, id)
	if m == nil {
		s.mu.Unlock()
		return ""
	}
	iid := s.newID()
	d := map[string]any{"id": iid, "application_id": Bot, "type": 3, "token": "itok-" + iid, "version": 1, "guild_id": Guild, "channel_id": channel,
		"member": map[string]any{"user": s.user(user), "nick": nil}, "message": s.view(m),
		"data": map[string]any{"custom_id": customID, "component_type": 2}}
	s.mu.Unlock()
	s.Dispatch("INTERACTION_CREATE", d)
	return iid
}

// Edit edits a message as its author.
func (s *Server) Edit(channel, id, content string) {
	s.mu.Lock()
	m := s.find(channel, id)
	if m == nil {
		s.mu.Unlock()
		return
	}
	m.Content = content
	ts := time.Now().UTC().Format(time.RFC3339Nano)
	m.EditedTimestamp = &ts
	v := s.view(m)
	s.mu.Unlock()
	s.Dispatch("MESSAGE_UPDATE", v)
}

// Delete deletes a message as its author.
func (s *Server) Delete(channel, id string) {
	s.mu.Lock()
	m := s.find(channel, id)
	if m == nil {
		s.mu.Unlock()
		return
	}
	e := s.remove(channel, m)
	s.mu.Unlock()
	s.Dispatch(e.t, e.d)
}

// React adds or takes back a reaction as user.
func (s *Server) React(user, channel, id, emoji string, add bool) {
	s.mu.Lock()
	m := s.find(channel, id)
	if m == nil {
		s.mu.Unlock()
		return
	}
	e, ok := react(m, user, emoji, add)
	s.mu.Unlock()
	if ok {
		s.Dispatch(e.t, e.d)
	}
}

// Messages are a channel's (or thread's) messages, oldest first, with the
// nonce each was posted with.
func (s *Server) Messages(channel string) []Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Message
	for _, m := range s.msgs[channel] {
		v := s.view(m)
		v.Nonce = m.Nonce
		out = append(out, v)
	}
	return out
}

// The Gateway.

type frame struct {
	Op int             `json:"op"`
	D  json.RawMessage `json:"d"`
	S  *int            `json:"s,omitempty"`
	T  *string         `json:"t,omitempty"`
}

// Dispatch logs an event and sends it to every open connection.
func (s *Server) Dispatch(t string, d any) {
	raw, _ := json.Marshal(d)
	s.mu.Lock()
	s.seq++
	ev := dispatch{S: s.seq, T: t, D: raw}
	s.log = append(s.log, ev)
	s.mu.Unlock()
	s.broadcast()
}

// wake signals each connection's writer that the log grew.
func (s *Server) broadcast() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, w := range s.wakers {
		select {
		case w <- struct{}{}:
		default:
		}
	}
}

// Drop closes every open Gateway connection abruptly, as a network
// failure would; sessions stay resumable.
func (s *Server) Drop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for c, cancel := range s.conns {
		cancel()
		_ = c.CloseNow()
	}
}

// Invalidate makes every session unresumable: the next Resume gets
// Invalid Session (false) and must Identify again.
func (s *Server) Invalidate() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id := range s.sessions {
		s.sessions[id] = false
	}
}

// Open is how many Gateway connections are open now.
func (s *Server) Open() int { s.mu.Lock(); defer s.mu.Unlock(); return s.open }

// Stats are the Gateway's counts.
func (s *Server) Stats() (maxOpen, idents, resumes int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.MaxOpen, s.Idents, s.Resumes
}

func (s *Server) gateway(w http.ResponseWriter, r *http.Request) {
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	wake := make(chan struct{}, 1)
	s.mu.Lock()
	s.conns[c] = cancel
	s.wakers = append(s.wakers, wake)
	s.open++
	if s.open > s.MaxOpen {
		s.MaxOpen = s.open
	}
	s.mu.Unlock()
	defer func() {
		cancel()
		s.mu.Lock()
		delete(s.conns, c)
		for i, x := range s.wakers {
			if x == wake {
				s.wakers = append(s.wakers[:i], s.wakers[i+1:]...)
				break
			}
		}
		s.open--
		s.mu.Unlock()
		_ = c.CloseNow()
	}()
	c.SetReadLimit(1 << 20)
	hb := s.o.Heartbeat
	if hb == 0 {
		hb = 40 * time.Second
	}
	var wmu sync.Mutex
	send := func(op int, d any, seq *int, t *string) error {
		raw, _ := json.Marshal(d)
		b, _ := json.Marshal(frame{Op: op, D: raw, S: seq, T: t})
		wmu.Lock()
		defer wmu.Unlock()
		wctx, wc := context.WithTimeout(ctx, 5*time.Second)
		defer wc()
		return c.Write(wctx, websocket.MessageText, b)
	}
	if err := send(10, map[string]any{"heartbeat_interval": hb.Milliseconds()}, nil, nil); err != nil {
		return
	}
	// Read the Identify or Resume
	_, raw, err := c.Read(ctx)
	if err != nil {
		return
	}
	var f frame
	_ = json.Unmarshal(raw, &f)
	var from int // send log entries after this seq
	switch f.Op {
	case 2:
		var id struct {
			Token string `json:"token"`
		}
		_ = json.Unmarshal(f.D, &id)
		if id.Token != s.o.Token {
			_ = c.Close(4004, "Authentication failed.")
			return
		}
		s.mu.Lock()
		s.Idents++
		session := "sess-" + s.newID()
		s.sessions[session] = true
		s.seq++
		ready := s.seq
		threads := []Channel{}
		for _, ch := range s.channels {
			if ch.Type == 11 {
				threads = append(threads, *ch)
			}
		}
		base := s.base
		s.mu.Unlock()
		t := "READY"
		if err := send(0, map[string]any{"v": 10, "session_id": session, "resume_gateway_url": strings.Replace(base, "http", "ws", 1) + "/gateway", "user": s.user(Bot),
			"guilds": []map[string]any{{"id": Guild, "unavailable": true}}}, &ready, &t); err != nil {
			return
		}
		s.mu.Lock()
		s.seq++
		gc := s.seq
		s.mu.Unlock()
		t2 := "GUILD_CREATE"
		if err := send(0, map[string]any{"id": Guild, "threads": threads}, &gc, &t2); err != nil {
			return
		}
		from = gc
	case 6:
		var rs struct {
			Token     string `json:"token"`
			SessionID string `json:"session_id"`
			Seq       int    `json:"seq"`
		}
		_ = json.Unmarshal(f.D, &rs)
		s.mu.Lock()
		ok := rs.Token == s.o.Token && s.sessions[rs.SessionID]
		if ok {
			s.Resumes++
		}
		s.mu.Unlock()
		if !ok {
			_ = send(9, false, nil, nil)
			_ = c.Close(websocket.StatusNormalClosure, "invalid session")
			return
		}
		from = rs.Seq
	default:
		_ = c.Close(4003, "Not authenticated.")
		return
	}
	resumed := f.Op == 6
	// Heartbeats in, ACKs out
	go func() {
		for {
			_, raw, err := c.Read(ctx)
			if err != nil {
				cancel()
				return
			}
			var in frame
			_ = json.Unmarshal(raw, &in)
			if in.Op == 1 {
				_ = send(11, nil, nil, nil)
			}
		}
	}()
	for {
		s.mu.Lock()
		var pending []dispatch
		for _, e := range s.log {
			if e.S > from {
				pending = append(pending, e)
			}
		}
		s.mu.Unlock()
		sort.Slice(pending, func(i, j int) bool { return pending[i].S < pending[j].S })
		for _, e := range pending {
			seq, t := e.S, e.T
			if err := send(0, e.D, &seq, &t); err != nil {
				return
			}
			from = e.S
		}
		if resumed {
			resumed = false
			t := "RESUMED"
			s.mu.Lock()
			seq := s.seq
			s.mu.Unlock()
			if seq < from {
				seq = from
			}
			if err := send(0, map[string]any{}, &seq, &t); err != nil {
				return
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-wake:
		case <-time.After(500 * time.Millisecond):
		}
	}
}
