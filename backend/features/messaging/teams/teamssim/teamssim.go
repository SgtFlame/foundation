// Package teamssim is a pretend Microsoft Graph for chat.teams's tests
// (forge 26i), written from Graph's v1.0 reference as graphtest was for
// calendars: one team (Axiom) with three channels (general and random
// standard, secret private), a one on one chat with Dana and a group
// chat, their members, channel messages with replies and chat messages
// (newest first, $top pages with nextLink, soft deletes kept with
// deletedDateTime), edits by their author only, setReaction and
// unsetReaction, files folders in a drive with uploads by PUT, and
// change notification subscriptions: their URL (and lifecycle URL)
// checked with ?validationToken= before they are made, at most an hour
// for chat messages, renewed by PATCH, listed, removed, reauthorized, and
// notified to over HTTP on every change, lifecycle notifications sent on
// demand. Bearer tokens are checked; FailNext scripts a refusal.
package teamssim

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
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
)

// The pretend tenant.
const (
	Team      = "7d3c2b1a-0000-4000-8000-00000000a710"
	General   = "19:general0001@thread.tacv2"
	Random    = "19:random0002@thread.tacv2"
	Secret    = "19:secret0003@thread.tacv2"
	Me        = "a0000000-0000-4000-8000-0000000000a1" // the signed-in person
	Dana      = "d0000000-0000-4000-8000-0000000000d1"
	Lee       = "e0000000-0000-4000-8000-0000000000e1"
	DanaChat  = "19:" + Me + "_" + Dana + "@unq.gbl.spaces"
	GroupChat = "19:group0004@thread.v2"
	TenantID  = "f0000000-0000-4000-8000-0000000000f1"
)

// MaxSubscription is the longest a chat message subscription lasts.
const MaxSubscription = time.Hour

var names = map[string]string{Me: "Ana Axiom", Dana: "Dana", Lee: "Lee"}

// Options configure the server: Token the bearer token it takes, Now the
// clock.
type Options struct {
	Token string
	Now   func() time.Time
}

// Reaction is one person's reaction.
type Reaction struct {
	Type string
	User string
	At   time.Time
}

// Message is a message as the server keeps it.
type Message struct {
	ID          string
	Channel     string
	ReplyTo     string
	From        string
	Content     string
	ContentType string
	// Subject is a channel post's title (forge 26k-4a); replies and chat
	// messages have none.
	Subject     string
	Mentions    []json.RawMessage
	Attachments []json.RawMessage
	Reactions   []Reaction
	Created     time.Time
	Modified    time.Time
	Edited      time.Time
	Deleted     time.Time
}

// Subscription is a change notification subscription.
type Subscription struct {
	ID           string
	Resource     string
	ChangeType   string
	URL          string
	LifecycleURL string
	ClientState  string
	Expires      time.Time
	Reauthorized int
}

type channel struct {
	ID, Name, Kind string // Kind: standard, private, oneOnOne, group
	Members        []string
	Chat           bool
}

type item struct {
	ID, Name, Drive, Folder, Type, GUID string
	Size                                int64
	At                                  time.Time
}

// Server is the pretend Graph.
type Server struct {
	mu       sync.Mutex
	o        Options
	base     string
	channels []*channel
	msgs     map[string][]*Message // by channel: top-level messages and chat messages, oldest first
	replies  map[string][]*Message // by channel/thread
	last     int64
	items    []*item
	subs     map[string]*Subscription
	requests []string
	fail     []failure
	hc       *http.Client
}

type failure struct {
	status     int
	retryAfter int
}

// New makes the server.
func New(o Options) *Server {
	s := &Server{o: o, msgs: map[string][]*Message{}, replies: map[string][]*Message{}, subs: map[string]*Subscription{}, hc: &http.Client{Timeout: 10 * time.Second}}
	s.channels = []*channel{
		{ID: General, Name: "General", Kind: "standard", Members: []string{Me, Dana, Lee}},
		{ID: Random, Name: "Random", Kind: "standard", Members: []string{Me, Dana, Lee}},
		{ID: Secret, Name: "Secret", Kind: "private", Members: []string{Me, Dana}},
		{ID: DanaChat, Kind: "oneOnOne", Members: []string{Me, Dana}, Chat: true},
		{ID: GroupChat, Name: "Launch", Kind: "group", Members: []string{Me, Dana, Lee}, Chat: true},
	}
	return s
}

// SetBase sets the address the server is served at, for nextLinks and
// file URLs.
func (s *Server) SetBase(u string) { s.mu.Lock(); s.base = strings.TrimRight(u, "/"); s.mu.Unlock() }

func (s *Server) now() time.Time {
	if s.o.Now != nil {
		return s.o.Now().UTC()
	}
	return time.Now().UTC()
}

func random(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (s *Server) channel(id string) *channel {
	for _, c := range s.channels {
		if c.ID == id {
			return c
		}
	}
	return nil
}

// nextID is a new message id: the milliseconds now, kept increasing.
func (s *Server) nextID() string {
	n := s.now().UnixMilli()
	if n <= s.last {
		n = s.last + 1
	}
	s.last = n
	return strconv.FormatInt(n, 10)
}

// --- What tests do outside the API --------------------------------------

// Post posts as user in a channel or chat (a reply when thread is set)
// and notifies; it gives the message's Graph id.
func (s *Server) Post(user, ch, text, thread string) string {
	s.mu.Lock()
	m := s.add(user, ch, thread, "<p>"+text+"</p>", "html", nil, nil)
	s.mu.Unlock()
	s.notify(ch, thread, m.ID, "created")
	return m.ID
}

// PostTopic posts a channel post with a subject as user and notifies; it
// gives the message's Graph id.
func (s *Server) PostTopic(user, ch, subject, text string) string {
	s.mu.Lock()
	m := s.add(user, ch, "", "<p>"+text+"</p>", "html", nil, nil)
	m.Subject = subject
	s.mu.Unlock()
	s.notify(ch, "", m.ID, "created")
	return m.ID
}

// Edit changes a message's text, as its author.
func (s *Server) Edit(ch, id, text string) {
	s.mu.Lock()
	m := s.find(ch, id)
	thread := ""
	if m != nil {
		now := s.now()
		m.Content, m.ContentType, m.Edited, m.Modified = "<p>"+text+"</p>", "html", now, now
		thread = m.ReplyTo
	}
	s.mu.Unlock()
	if m != nil {
		s.notify(ch, thread, id, "updated")
	}
}

// Delete soft-deletes a message.
func (s *Server) Delete(ch, id string) {
	s.mu.Lock()
	m := s.find(ch, id)
	thread := ""
	if m != nil {
		m.Deleted, m.Modified, m.Content = s.now(), s.now(), ""
		thread = m.ReplyTo
	}
	s.mu.Unlock()
	if m != nil {
		s.notify(ch, thread, id, "deleted")
	}
}

// React adds or takes back a reaction.
func (s *Server) React(user, ch, id, reaction string, add bool) {
	s.mu.Lock()
	m := s.find(ch, id)
	thread := ""
	if m != nil {
		s.react(m, user, reaction, add)
		thread = m.ReplyTo
	}
	s.mu.Unlock()
	if m != nil {
		s.notify(ch, thread, id, "updated")
	}
}

// AddChannel makes a standard channel and notifies.
func (s *Server) AddChannel(name string) string {
	s.mu.Lock()
	id := "19:" + strings.ToLower(name) + random(3) + "@thread.tacv2"
	s.channels = append(s.channels, &channel{ID: id, Name: name, Kind: "standard", Members: []string{Me, Dana, Lee}})
	s.mu.Unlock()
	s.notifyChannel(id)
	return id
}

// Messages are a channel's (or chat's) top-level messages and a thread's
// replies, deleted ones too, oldest first.
func (s *Server) Messages(ch string) []Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Message
	for _, m := range s.msgs[ch] {
		out = append(out, *m)
		for _, r := range s.replies[ch+"/"+m.ID] {
			out = append(out, *r)
		}
	}
	return out
}

// Subscriptions are the live subscriptions, by id.
func (s *Server) Subscriptions() []Subscription {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expire()
	var out []Subscription
	for _, x := range s.subs {
		out = append(out, *x)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Resource < out[j].Resource || (out[i].Resource == out[j].Resource && out[i].ID < out[j].ID)
	})
	return out
}

// Requests are the requests served, "METHOD path".
func (s *Server) Requests() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.requests...)
}

// FailNext refuses the next request with status (and Retry-After).
func (s *Server) FailNext(status, retryAfter int) {
	s.mu.Lock()
	s.fail = append(s.fail, failure{status, retryAfter})
	s.mu.Unlock()
}

// Drop removes a subscription without telling (as Graph may).
func (s *Server) Drop(id string) { s.mu.Lock(); delete(s.subs, id); s.mu.Unlock() }

// Remove removes a subscription and sends its subscriptionRemoved
// lifecycle notification.
func (s *Server) Remove(id string) {
	s.mu.Lock()
	x, ok := s.subs[id]
	delete(s.subs, id)
	s.mu.Unlock()
	if ok {
		s.lifecycle(*x, "subscriptionRemoved")
	}
}

// Lifecycle sends a lifecycle notification (reauthorizationRequired,
// missed) for a live subscription.
func (s *Server) Lifecycle(id, event string) {
	s.mu.Lock()
	x, ok := s.subs[id]
	s.mu.Unlock()
	if ok {
		s.lifecycle(*x, event)
	}
}

// --- Keeping messages ------------------------------------------------------

func (s *Server) add(user, ch, thread, content, ct string, mentions, atts []json.RawMessage) *Message {
	now := s.now()
	m := &Message{ID: s.nextID(), Channel: ch, ReplyTo: thread, From: user, Content: content, ContentType: ct, Mentions: mentions, Attachments: atts, Created: now, Modified: now}
	if thread != "" {
		s.replies[ch+"/"+thread] = append(s.replies[ch+"/"+thread], m)
	} else {
		s.msgs[ch] = append(s.msgs[ch], m)
	}
	return m
}

func (s *Server) find(ch, id string) *Message {
	for _, m := range s.msgs[ch] {
		if m.ID == id {
			return m
		}
		for _, r := range s.replies[ch+"/"+m.ID] {
			if r.ID == id {
				return r
			}
		}
	}
	return nil
}

func (s *Server) react(m *Message, user, t string, add bool) {
	for i, r := range m.Reactions {
		if r.User == user && r.Type == t {
			if !add {
				m.Reactions = append(m.Reactions[:i], m.Reactions[i+1:]...)
				m.Modified = s.now()
			}
			return
		}
	}
	if add {
		m.Reactions = append(m.Reactions, Reaction{Type: t, User: user, At: s.now()})
		m.Modified = s.now()
	}
}

func ts(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t.UTC().Format("2006-01-02T15:04:05.000Z")
}

func (s *Server) messageJSON(m *Message) map[string]any {
	c := s.channel(m.Channel)
	out := map[string]any{"id": m.ID, "messageType": "message", "createdDateTime": ts(m.Created), "lastModifiedDateTime": ts(m.Modified),
		"lastEditedDateTime": ts(m.Edited), "deletedDateTime": ts(m.Deleted), "etag": strconv.FormatInt(m.Modified.UnixMilli(), 10),
		"from": map[string]any{"user": map[string]any{"id": m.From, "displayName": names[m.From], "userIdentityType": "aadUser"}},
		"body": map[string]any{"contentType": m.ContentType, "content": m.Content}, "attachments": []any{}, "mentions": []any{}, "reactions": []any{}}
	if m.ReplyTo != "" {
		out["replyToId"] = m.ReplyTo
	}
	out["subject"] = nilIf(m.Subject)
	if c != nil && c.Chat {
		out["chatId"] = c.ID
	} else {
		out["channelIdentity"] = map[string]string{"teamId": Team, "channelId": m.Channel}
	}
	if len(m.Attachments) > 0 {
		out["attachments"] = m.Attachments
	}
	if len(m.Mentions) > 0 {
		out["mentions"] = m.Mentions
	}
	var rs []any
	for _, r := range m.Reactions {
		rs = append(rs, map[string]any{"reactionType": r.Type, "displayName": r.Type, "createdDateTime": ts(r.At), "user": map[string]any{"user": map[string]any{"id": r.User}}})
	}
	if len(rs) > 0 {
		out["reactions"] = rs
	}
	return out
}

// --- Serving ---------------------------------------------------------------

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if v != nil {
		_ = json.NewEncoder(w).Encode(v)
	}
}

func fail(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": msg}})
}

// ServeHTTP serves Graph under /v1.0, and file contents under /files.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/v1.0")
	s.mu.Lock()
	s.requests = append(s.requests, r.Method+" "+path)
	if len(s.fail) > 0 {
		f := s.fail[0]
		s.fail = s.fail[1:]
		s.mu.Unlock()
		if f.retryAfter > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(f.retryAfter))
		}
		fail(w, f.status, "TooManyRequests", "scripted refusal")
		return
	}
	s.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer "+s.o.Token {
		fail(w, http.StatusUnauthorized, "InvalidAuthenticationToken", "Access token is empty or invalid")
		return
	}
	var body []byte
	if r.Body != nil {
		body, _ = io.ReadAll(io.LimitReader(r.Body, 32<<20))
	}
	q := r.URL.Query()
	switch {
	case strings.HasPrefix(path, "/subscriptions"):
		s.subscriptions(w, r.Method, strings.TrimPrefix(path, "/subscriptions"), body)
		return
	case strings.HasPrefix(path, "/drives/") || strings.HasPrefix(path, "/me/drive/"):
		s.drive(w, r, path, body)
		return
	}
	seg := strings.Split(strings.Trim(path, "/"), "/")
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case r.Method == http.MethodGet && path == "/me":
		writeJSON(w, 200, map[string]string{"id": Me, "displayName": names[Me], "mail": "ana@axiom.example"})
	case r.Method == http.MethodGet && path == "/me/chats":
		var out []any
		for _, c := range s.channels {
			if c.Chat {
				out = append(out, map[string]any{"id": c.ID, "topic": nilIf(c.Name), "chatType": c.Kind, "members": s.membersJSON(c.Members)})
			}
		}
		s.page(w, r, out)
	case len(seg) >= 2 && seg[0] == "teams":
		if seg[1] != Team {
			fail(w, 404, "NotFound", "No team found with Group Id "+seg[1])
			return
		}
		switch {
		case len(seg) == 3 && seg[2] == "channels" && r.Method == http.MethodGet:
			var out []any
			for _, c := range s.channels {
				if !c.Chat {
					out = append(out, map[string]any{"id": c.ID, "displayName": c.Name, "description": c.Name + " talk", "membershipType": c.Kind, "isArchived": false})
				}
			}
			s.page(w, r, out)
		case len(seg) == 3 && seg[2] == "members":
			s.page(w, r, s.membersJSON([]string{Me, Dana, Lee}))
		case len(seg) >= 4 && seg[2] == "channels":
			c := s.channel(seg[3])
			if c == nil || c.Chat {
				fail(w, 404, "NotFound", "Channel not found")
				return
			}
			s.conversation(w, r, c, seg[4:], body, q)
		default:
			fail(w, 404, "NotFound", "Resource not found")
		}
	case len(seg) >= 2 && seg[0] == "chats":
		c := s.channel(seg[1])
		if c == nil || !c.Chat {
			fail(w, 404, "NotFound", "Chat not found")
			return
		}
		s.conversation(w, r, c, seg[2:], body, q)
	default:
		fail(w, 404, "NotFound", "Resource not found: "+path)
	}
}

func nilIf(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func (s *Server) membersJSON(ids []string) []any {
	var out []any
	for _, id := range ids {
		out = append(out, map[string]any{"id": "mem-" + id[:8], "userId": id, "displayName": names[id], "email": strings.ToLower(names[id]) + "@axiom.example", "roles": []string{}})
	}
	return out
}

// page answers a collection a $top page at a time, with a nextLink.
func (s *Server) page(w http.ResponseWriter, r *http.Request, all []any) {
	top, _ := strconv.Atoi(r.URL.Query().Get("$top"))
	if top <= 0 || top > 50 {
		top = 50
	}
	skip, _ := strconv.Atoi(r.URL.Query().Get("$skiptoken"))
	end := min(skip+top, len(all))
	if skip > len(all) {
		skip = len(all)
	}
	out := map[string]any{"value": append([]any{}, all[skip:end]...)}
	if end < len(all) {
		q := r.URL.Query()
		q.Set("$skiptoken", strconv.Itoa(end))
		q.Set("$top", strconv.Itoa(top))
		out["@odata.nextLink"] = s.base + r.URL.Path + "?" + q.Encode()
	}
	writeJSON(w, 200, out)
}

// conversation serves a channel's or chat's members, files folder and
// messages; rest is the path after the channel.
func (s *Server) conversation(w http.ResponseWriter, r *http.Request, c *channel, rest []string, body []byte, q url.Values) {
	switch {
	case len(rest) == 1 && rest[0] == "members":
		s.page(w, r, s.membersJSON(c.Members))
		return
	case len(rest) == 1 && rest[0] == "filesFolder" && !c.Chat:
		writeJSON(w, 200, map[string]any{"id": "folder-" + short(c.ID), "name": c.Name, "parentReference": map[string]string{"driveId": "drive-team"}})
		return
	case len(rest) == 0 || rest[0] != "messages":
		fail(w, 404, "NotFound", "Resource not found")
		return
	}
	rest = rest[1:]
	if !contains(c.Members, Me) {
		fail(w, 403, "Forbidden", "Not a member")
		return
	}
	list := func(ms []*Message) {
		var out []any
		for i := len(ms) - 1; i >= 0; i-- { // newest first
			out = append(out, s.messageJSON(ms[i]))
		}
		s.page(w, r, out)
	}
	if len(rest) == 0 {
		switch r.Method {
		case http.MethodGet:
			list(s.msgs[c.ID])
		case http.MethodPost:
			s.create(w, c, "", body)
		default:
			fail(w, 405, "MethodNotAllowed", "")
		}
		return
	}
	m := s.find(c.ID, rest[0])
	if m == nil || m.ReplyTo != "" {
		fail(w, 404, "NotFound", "Message not found")
		return
	}
	rest = rest[1:]
	if len(rest) >= 1 && rest[0] == "replies" {
		if c.Chat {
			fail(w, 400, "BadRequest", "Chats have no replies")
			return
		}
		if len(rest) == 1 {
			switch r.Method {
			case http.MethodGet:
				list(s.replies[c.ID+"/"+m.ID])
			case http.MethodPost:
				s.create(w, c, m.ID, body)
			default:
				fail(w, 405, "MethodNotAllowed", "")
			}
			return
		}
		var reply *Message
		for _, x := range s.replies[c.ID+"/"+m.ID] {
			if x.ID == rest[1] {
				reply = x
			}
		}
		if reply == nil {
			fail(w, 404, "NotFound", "Reply not found")
			return
		}
		m, rest = reply, rest[2:]
	}
	s.one(w, r, c, m, rest, body)
}

// one serves a message: read, edit, soft delete and reactions.
func (s *Server) one(w http.ResponseWriter, r *http.Request, c *channel, m *Message, rest []string, body []byte) {
	thread := m.ReplyTo
	switch {
	case len(rest) == 0 && r.Method == http.MethodGet:
		writeJSON(w, 200, s.messageJSON(m))
	case len(rest) == 0 && r.Method == http.MethodPatch:
		if m.From != Me {
			fail(w, 403, "Forbidden", "Only the sender may update a message")
			return
		}
		if !m.Deleted.IsZero() {
			fail(w, 404, "NotFound", "Message was deleted")
			return
		}
		var in struct {
			Body struct {
				ContentType string `json:"contentType"`
				Content     string `json:"content"`
			} `json:"body"`
			Mentions    []json.RawMessage `json:"mentions"`
			Attachments []json.RawMessage `json:"attachments"`
			Subject     *string           `json:"subject"`
		}
		if json.Unmarshal(body, &in) != nil {
			fail(w, 400, "BadRequest", "unreadable")
			return
		}
		if in.Subject != nil && m.ReplyTo == "" && !c.Chat {
			m.Subject = *in.Subject
		}
		now := s.now()
		m.Content, m.ContentType, m.Mentions, m.Attachments, m.Edited, m.Modified = in.Body.Content, in.Body.ContentType, in.Mentions, in.Attachments, now, now
		w.WriteHeader(204)
		go s.notify(c.ID, thread, m.ID, "updated")
	case len(rest) == 1 && rest[0] == "softDelete" && r.Method == http.MethodPost:
		if m.From != Me {
			fail(w, 403, "Forbidden", "Only the sender may delete a message")
			return
		}
		if m.Deleted.IsZero() {
			m.Deleted, m.Modified, m.Content = s.now(), s.now(), ""
			go s.notify(c.ID, thread, m.ID, "deleted")
		}
		w.WriteHeader(204)
	case len(rest) == 1 && (rest[0] == "setReaction" || rest[0] == "unsetReaction") && r.Method == http.MethodPost:
		var in struct {
			ReactionType string `json:"reactionType"`
		}
		if json.Unmarshal(body, &in) != nil || in.ReactionType == "" {
			fail(w, 400, "BadRequest", "reactionType is required")
			return
		}
		before := len(m.Reactions)
		s.react(m, Me, in.ReactionType, rest[0] == "setReaction")
		w.WriteHeader(204)
		if len(m.Reactions) != before {
			go s.notify(c.ID, thread, m.ID, "updated")
		}
	default:
		fail(w, 404, "NotFound", "Resource not found")
	}
}

// create posts a message (or reply) as the signed-in person.
func (s *Server) create(w http.ResponseWriter, c *channel, thread string, body []byte) {
	var in struct {
		Body struct {
			ContentType string `json:"contentType"`
			Content     string `json:"content"`
		} `json:"body"`
		Mentions    []json.RawMessage `json:"mentions"`
		Attachments []json.RawMessage `json:"attachments"`
		Subject     string            `json:"subject"`
	}
	if json.Unmarshal(body, &in) != nil || in.Body.Content == "" {
		fail(w, 400, "BadRequest", "body.content is required")
		return
	}
	for _, a := range in.Attachments {
		var at struct{ ID, ContentType, ContentURL string }
		_ = json.Unmarshal(a, &at)
		if at.ContentType == "reference" && (at.ContentURL == "" || !strings.Contains(in.Body.Content, `<attachment id="`+at.ID+`">`)) {
			fail(w, 400, "BadRequest", "an attachment needs its contentUrl and its <attachment> tag in the body")
			return
		}
	}
	ct := in.Body.ContentType
	if ct == "" {
		ct = "text"
	}
	m := s.add(Me, c.ID, thread, in.Body.Content, ct, in.Mentions, in.Attachments)
	if thread == "" && !c.Chat {
		m.Subject = in.Subject
	}
	writeJSON(w, 201, s.messageJSON(m))
	go s.notify(c.ID, thread, m.ID, "created")
}

func contains(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}

func short(id string) string {
	id = strings.TrimPrefix(id, "19:")
	if i := strings.IndexAny(id, "@_"); i > 0 {
		id = id[:i]
	}
	return id
}

// --- Files -----------------------------------------------------------------

const chatFolder = "/me/drive/root:/Microsoft Teams Chat Files"

func (s *Server) itemJSON(it *item) map[string]any {
	return map[string]any{"id": it.ID, "name": it.Name, "size": it.Size, "webUrl": s.base + "/files/" + it.ID, "eTag": `"{` + strings.ToUpper(it.GUID) + `},1"`,
		"lastModifiedDateTime": ts(it.At), "file": map[string]string{"mimeType": it.Type}, "parentReference": map[string]string{"driveId": it.Drive}}
}

func (s *Server) drive(w http.ResponseWriter, r *http.Request, path string, body []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var drive, folder, rest string
	switch {
	case strings.HasPrefix(path, chatFolder):
		drive, folder, rest = "drive-me", "chat-files", strings.TrimPrefix(path, chatFolder)
		if rest != ":/children" {
			rest = strings.TrimPrefix(rest, ":")
		}
	case strings.HasPrefix(path, "/drives/drive-team/items/"):
		drive = "drive-team"
		rest = strings.TrimPrefix(path, "/drives/drive-team/items/")
		folder, rest, _ = strings.Cut(rest, ":")
		if f, after, ok := strings.Cut(folder, "/"); ok {
			folder, rest = f, "/"+after
		}
	default:
		fail(w, 404, "itemNotFound", "The resource could not be found")
		return
	}
	switch {
	case r.Method == http.MethodPut && strings.HasPrefix(rest, "/") && strings.HasSuffix(rest, ":/content"):
		name := strings.TrimSuffix(strings.TrimPrefix(rest, "/"), ":/content")
		it := &item{ID: "item-" + random(4), Name: name, Drive: drive, Folder: folder, Type: r.Header.Get("Content-Type"), GUID: fmt.Sprintf("%s-%s-4%s-8%s-%s", random(4), random(2), random(2)[1:], random(2)[1:], random(6)), Size: int64(len(body)), At: s.now()}
		for _, old := range s.items {
			if old.Drive == drive && old.Folder == folder && old.Name == name {
				it.ID, it.GUID = old.ID, old.GUID
				*old = *it
				writeJSON(w, 200, s.itemJSON(old))
				return
			}
		}
		s.items = append(s.items, it)
		writeJSON(w, 201, s.itemJSON(it))
	case r.Method == http.MethodGet && (rest == "/children" || rest == ":/children"):
		var out []any
		for i := len(s.items) - 1; i >= 0; i-- {
			if it := s.items[i]; it.Drive == drive && it.Folder == folder {
				out = append(out, s.itemJSON(it))
			}
		}
		writeJSON(w, 200, map[string]any{"value": out})
	default:
		fail(w, 404, "itemNotFound", "The resource could not be found")
	}
}

// --- Subscriptions -----------------------------------------------------------

func (s *Server) expire() {
	now := s.now()
	for id, x := range s.subs {
		if now.After(x.Expires) {
			delete(s.subs, id)
		}
	}
}

func (x Subscription) json() map[string]any {
	return map[string]any{"id": x.ID, "resource": x.Resource, "changeType": x.ChangeType, "notificationUrl": x.URL, "lifecycleNotificationUrl": nilIf(x.LifecycleURL),
		"expirationDateTime": x.Expires.Format(time.RFC3339Nano), "clientState": nil, "applicationId": "app-axiom", "creatorId": Me}
}

// known reports whether a resource is one the server notifies about.
func (s *Server) known(res string) bool {
	res = "/" + strings.TrimPrefix(res, "/")
	if res == "/users/"+Me+"/chats/getAllMessages" || res == "/teams/"+Team+"/channels" {
		return true
	}
	if rest, ok := strings.CutPrefix(res, "/teams/"+Team+"/channels/"); ok {
		c, tail, _ := strings.Cut(rest, "/")
		ch := s.channel(c)
		return ch != nil && !ch.Chat && tail == "messages"
	}
	if rest, ok := strings.CutPrefix(res, "/chats/"); ok {
		c, tail, _ := strings.Cut(rest, "/")
		ch := s.channel(c)
		return ch != nil && ch.Chat && tail == "messages"
	}
	return false
}

// validate checks a notification URL as Graph does: a POST with
// ?validationToken= answered 200 with the token as text/plain.
func (s *Server) validate(u string) error {
	tok := "Validation: Testing client application reachability for subscription Request-Id: " + random(8)
	sep := "?"
	if strings.Contains(u, "?") {
		sep = "&"
	}
	res, err := s.hc.Post(u+sep+"validationToken="+url.QueryEscape(tok), "text/plain", nil)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	got, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
	if res.StatusCode != 200 || string(got) != tok || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/plain") {
		return fmt.Errorf("answered %d %q", res.StatusCode, got)
	}
	return nil
}

func (s *Server) subscriptions(w http.ResponseWriter, method, rest string, body []byte) {
	switch {
	case rest == "" && method == http.MethodGet:
		s.mu.Lock()
		s.expire()
		var out []any
		for _, x := range s.subs {
			out = append(out, x.json())
		}
		s.mu.Unlock()
		writeJSON(w, 200, map[string]any{"value": out})
	case rest == "" && method == http.MethodPost:
		var in struct {
			ChangeType, NotificationURL, LifecycleNotificationURL, Resource, ExpirationDateTime, ClientState string
		}
		if json.Unmarshal(body, &in) != nil || in.NotificationURL == "" || in.Resource == "" || in.ChangeType == "" {
			fail(w, 400, "InvalidRequest", "changeType, notificationUrl and resource are required")
			return
		}
		exp, err := time.Parse(time.RFC3339Nano, in.ExpirationDateTime)
		s.mu.Lock()
		now, known := s.now(), s.known(in.Resource)
		s.mu.Unlock()
		switch {
		case err != nil || !exp.After(now):
			fail(w, 400, "InvalidRequest", "expirationDateTime is not in the future")
			return
		case exp.Sub(now) > MaxSubscription:
			fail(w, 400, "InvalidRequest", "Subscription expiration can only be 60 minutes in the future")
			return
		case !known:
			fail(w, 400, "InvalidRequest", "Resource '"+in.Resource+"' is not supported")
			return
		}
		for _, u := range []string{in.NotificationURL, in.LifecycleNotificationURL} {
			if u == "" {
				continue
			}
			if err := s.validate(u); err != nil {
				fail(w, 400, "ValidationError", "Subscription validation request failed: "+err.Error())
				return
			}
		}
		x := &Subscription{ID: random(8) + "-sub", Resource: in.Resource, ChangeType: in.ChangeType, URL: in.NotificationURL, LifecycleURL: in.LifecycleNotificationURL, ClientState: in.ClientState, Expires: exp.UTC()}
		s.mu.Lock()
		s.subs[x.ID] = x
		s.mu.Unlock()
		writeJSON(w, 201, x.json())
	default:
		id, action, _ := strings.Cut(strings.TrimPrefix(rest, "/"), "/")
		s.mu.Lock()
		defer s.mu.Unlock()
		s.expire()
		x, ok := s.subs[id]
		if !ok {
			fail(w, 404, "ResourceNotFound", "The object was not found")
			return
		}
		switch {
		case action == "" && method == http.MethodPatch:
			var in struct{ ExpirationDateTime string }
			_ = json.Unmarshal(body, &in)
			exp, err := time.Parse(time.RFC3339Nano, in.ExpirationDateTime)
			if err != nil || exp.Sub(s.now()) > MaxSubscription || !exp.After(s.now()) {
				fail(w, 400, "InvalidRequest", "expirationDateTime out of range")
				return
			}
			x.Expires = exp.UTC()
			writeJSON(w, 200, x.json())
		case action == "" && method == http.MethodDelete:
			delete(s.subs, id)
			w.WriteHeader(204)
		case action == "reauthorize" && method == http.MethodPost:
			x.Reauthorized++
			w.WriteHeader(204)
		default:
			fail(w, 405, "MethodNotAllowed", "")
		}
	}
}

func (s *Server) post(u string, v any) {
	raw, _ := json.Marshal(v)
	res, err := s.hc.Post(u, "application/json", bytes.NewReader(raw))
	if err == nil {
		_, _ = io.Copy(io.Discard, res.Body)
		res.Body.Close()
	}
}

// notify sends a change notification to every subscription the change
// matches.
func (s *Server) notify(ch, thread, id, change string) {
	s.mu.Lock()
	s.expire()
	c := s.channel(ch)
	var res string
	var match []string
	switch {
	case c == nil:
	case c.Chat:
		res = "chats('" + ch + "')/messages('" + id + "')"
		match = []string{"/chats/" + ch + "/messages"}
		for _, u := range c.Members {
			match = append(match, "/users/"+u+"/chats/getAllMessages")
		}
	default:
		res = "teams('" + Team + "')/channels('" + ch + "')/messages('" + id + "')"
		if thread != "" {
			res = "teams('" + Team + "')/channels('" + ch + "')/messages('" + thread + "')/replies('" + id + "')"
		}
		match = []string{"/teams/" + Team + "/channels/" + ch + "/messages"}
	}
	type send struct {
		url  string
		body any
	}
	var out []send
	for _, x := range s.subs {
		if contains(match, "/"+strings.TrimPrefix(x.Resource, "/")) && strings.Contains(x.ChangeType, change) {
			out = append(out, send{x.URL, map[string]any{"value": []any{map[string]any{"subscriptionId": x.ID, "subscriptionExpirationDateTime": x.Expires.Format(time.RFC3339Nano),
				"changeType": change, "resource": res, "clientState": x.ClientState, "tenantId": TenantID,
				"resourceData": map[string]any{"id": id, "@odata.type": "#Microsoft.Graph.chatMessage", "@odata.id": res}}}}})
		}
	}
	s.mu.Unlock()
	for _, o := range out {
		s.post(o.url, o.body)
	}
}

func (s *Server) notifyChannel(id string) {
	s.mu.Lock()
	var urls []string
	var bodies []any
	for _, x := range s.subs {
		if "/"+strings.TrimPrefix(x.Resource, "/") == "/teams/"+Team+"/channels" {
			res := "teams('" + Team + "')/channels('" + id + "')"
			urls = append(urls, x.URL)
			bodies = append(bodies, map[string]any{"value": []any{map[string]any{"subscriptionId": x.ID, "changeType": "created", "resource": res, "clientState": x.ClientState, "tenantId": TenantID,
				"resourceData": map[string]any{"id": id, "@odata.type": "#Microsoft.Graph.channel"}}}})
		}
	}
	s.mu.Unlock()
	for i := range urls {
		s.post(urls[i], bodies[i])
	}
}

func (s *Server) lifecycle(x Subscription, event string) {
	if x.LifecycleURL == "" {
		return
	}
	s.post(x.LifecycleURL, map[string]any{"value": []any{map[string]any{"subscriptionId": x.ID, "lifecycleEvent": event, "resource": x.Resource,
		"clientState": x.ClientState, "tenantId": TenantID, "subscriptionExpirationDateTime": x.Expires.Format(time.RFC3339Nano)}}})
}
