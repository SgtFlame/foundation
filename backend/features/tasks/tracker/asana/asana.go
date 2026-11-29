// Package asana is the tasks.asana connector type (forge 30j,
// documentation/Tasks.md › Built in forge 30j): tasks.tracker@1 on Asana's
// REST API (1.0) with a personal access token, so a project syncs with an
// Asana project (30h).
//
// An Asana project is the board and its sections are the lists. The
// mapping, where Asana differs from a Trello-like board:
//   - a card's version and updatedAt are the task's modified_at;
//   - our key is the task's external.gid (set at creation, which Asana
//     keeps and shows to nobody); a create looks for it among the project's
//     tasks before making another;
//   - a comment's key is a last line of its text, "[axiom-comment]: #<key>",
//     which Asana shows (it has no hidden text);
//   - the checklist is the task's subtasks; only the first assignee syncs,
//     descriptions are plain text (notes), and due and start are dates
//     (Asana's due_on and start_on: a time of day is dropped);
//   - labels are the workspace's tags;
//   - archived is completed, and card.list leaves completed tasks out
//     unless asked for archived ones;
//   - a position is the task's place in the project's order, times 1024.
//
// Changes are polled: Watch reads each open project's event stream with
// Asana's sync tokens as its cursor. A token Asana no longer knows (a 412)
// is a full resync: every task is reported as changed with an id made from
// its version, so nothing missed stays missed. Asana's rate limit answers
// rateLimited with the Retry-After it gives.
package asana

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/infra/providers"
	"github.com/SgtFlame/foundation/backend/features/tasks/tracker"
)

// TypeID is the connector type.
const TypeID = "tasks.asana"

// API is Asana's REST API root.
const API = "https://app.asana.com"

// SettingsSchema is tasks.asana's settings.
const SettingsSchema = `{"type":"object","properties":{
  "token":{"type":"secret","title":"Personal access token","description":"A personal access token from Asana's developer console (My apps › Personal access tokens)"},
  "workspace":{"type":"string","title":"Workspace","description":"The workspace's gid, for the projects and tags; the token's first workspace when left out"},
  "pollSeconds":{"type":"integer","title":"Poll every","description":"Seconds between reads of the projects' changes; 20 when left out","minimum":5,"maximum":3600}},
  "required":["token"]}`

// Type is tasks.asana.
func Type() connectors.Type {
	return connectors.Type{
		ID: TypeID, Contracts: []string{tracker.Ref}, Source: connectors.SourceBuiltin, Settings: json.RawMessage(SettingsSchema),
		Meta: connectors.Meta{Title: "Asana", Description: "Syncs tasks with Asana projects through Asana's REST API with a personal access token: implements tasks.tracker@1 with projects as boards, sections as lists, tasks (with their assignee, tags, dates and subtasks as the checklist) and comments, and polls each project's event stream for changes.", Tags: []string{"tasks", "tracker", "asana", "project management"}},
	}
}

// Settings are a connection's settings, resolved.
type Settings struct {
	Token       string `json:"token"`
	Workspace   string `json:"workspace"`
	PollSeconds int    `json:"pollSeconds"`
}

// Options are for tests: Base replaces the API's root, HTTP the client,
// Poll the time between Watch's reads.
type Options struct {
	Base string
	HTTP *http.Client
	Poll time.Duration
}

// Impl is the adapter implementation.
func Impl(o Options) adapter.Impl {
	return adapter.Impl{Type: TypeID, Open: func(ctx adapter.Context, conn adapter.Connection) (adapter.Session, error) {
		var st Settings
		if len(conn.Settings) > 0 {
			if err := json.Unmarshal(conn.Settings, &st); err != nil {
				return nil, connectors.Errorf(connectors.CodeInvalid, "the connection's settings are not valid: %v", err)
			}
		}
		return New(st, o)
	}}
}

// Session is one connection's Asana account.
type Session struct {
	c    providers.Client
	poll time.Duration
	mu   sync.Mutex
	ws   string
	made map[string]string // keys this session made → task id
}

// New opens a session from settings.
func New(st Settings, o Options) (*Session, error) {
	if st.Token == "" {
		return nil, connectors.Errorf(connectors.CodeInvalid, "the personal access token is required")
	}
	base := o.Base
	if base == "" {
		base = API
	}
	hc := o.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: providers.DefaultTimeout}
	}
	poll := o.Poll
	if poll == 0 && st.PollSeconds > 0 {
		poll = time.Duration(st.PollSeconds) * time.Second
	}
	if poll == 0 {
		poll = 20 * time.Second
	}
	auth := "Bearer " + st.Token
	return &Session{poll: poll, ws: st.Workspace, made: map[string]string{}, c: providers.Client{Base: base, HTTP: hc, Message: message,
		Auth: func(r *http.Request) { r.Header.Set("Authorization", auth) }}}, nil
}

// syncMark is how a 412's new sync token travels in its error message.
const syncMark = " [sync:"

// message reads Asana's error: errors[0].message; a body with a sync token
// (the 412 of an event read) has it appended.
func message(body []byte) string {
	var e struct {
		Errors []struct{ Message string }
		Sync   string
	}
	if json.Unmarshal(body, &e) != nil {
		s := strings.TrimSpace(string(body))
		if len(s) > 200 {
			s = s[:200]
		}
		return s
	}
	msg := ""
	if len(e.Errors) > 0 {
		msg = e.Errors[0].Message
	}
	if e.Sync != "" {
		msg += syncMark + e.Sync + "]"
	}
	return msg
}

// Close closes nothing.
func (s *Session) Close() error { return nil }

type envelope struct {
	Data     json.RawMessage `json:"data"`
	NextPage *struct {
		Offset string `json:"offset"`
	} `json:"next_page"`
	Sync    string `json:"sync"`
	HasMore bool   `json:"has_more"`
}

// call calls Asana with body as `{"data": body}`; Asana's "Not a
// recognized ID" (a 400) is notFound, and a 429 gives its Retry-After.
func (s *Session) call(ctx context.Context, method, path string, q url.Values, body any) (envelope, error) {
	var in any
	if body != nil {
		in = map[string]any{"data": body}
	}
	var env envelope
	h, err := s.c.Do(ctx, method, "/api/1.0"+path, q, in, &env)
	ce := connectors.AsError(err)
	if ce == nil {
		return env, err
	}
	if ce.Code == connectors.CodeInvalid && strings.Contains(ce.Message, "Not a recognized ID") {
		return env, connectors.Errorf(connectors.CodeNotFound, "%s", ce.Message)
	}
	if ce.Code == connectors.CodeRateLimited {
		ce.RetryAfterMs = 30_000
		if h != nil {
			if n, err := strconv.Atoi(h.Get("Retry-After")); err == nil && n > 0 {
				ce.RetryAfterMs = int64(n) * 1000
			}
		}
	}
	return env, ce
}

func get[T any](s *Session, ctx context.Context, path string, q url.Values) (T, error) {
	var v T
	env, err := s.call(ctx, http.MethodGet, path, q, nil)
	if err != nil {
		return v, err
	}
	if len(env.Data) > 0 {
		if err := json.Unmarshal(env.Data, &v); err != nil {
			return v, connectors.Errorf(connectors.CodeUnavailable, "Asana's answer to %s is not what it should be: %v", path, err)
		}
	}
	return v, nil
}

// pages reads every page of a list.
func pages[T any](s *Session, ctx context.Context, path string, q url.Values) ([]T, error) {
	var out []T
	q = cloneQ(q)
	q.Set("limit", "100")
	for i := 0; i < 10000; i++ {
		env, err := s.call(ctx, http.MethodGet, path, q, nil)
		if err != nil {
			return nil, err
		}
		var page []T
		if err := json.Unmarshal(env.Data, &page); err != nil {
			return nil, connectors.Errorf(connectors.CodeUnavailable, "Asana's answer to %s is not what it should be: %v", path, err)
		}
		out = append(out, page...)
		if env.NextPage == nil || env.NextPage.Offset == "" {
			break
		}
		q.Set("offset", env.NextPage.Offset)
	}
	return out, nil
}

func cloneQ(q url.Values) url.Values {
	out := url.Values{}
	for k, v := range q {
		out[k] = slices.Clone(v)
	}
	return out
}

// Asana's shapes.
type gidRef struct {
	GID string `json:"gid"`
}

type aUser struct {
	GID   string `json:"gid"`
	Name  string `json:"name"`
	Email string `json:"email"`
}

type aTask struct {
	GID         string  `json:"gid"`
	Name        string  `json:"name"`
	Notes       string  `json:"notes"`
	Completed   bool    `json:"completed"`
	ModifiedAt  string  `json:"modified_at"`
	DueOn       *string `json:"due_on"`
	DueAt       *string `json:"due_at"`
	StartOn     *string `json:"start_on"`
	Assignee    *gidRef `json:"assignee"`
	Tags        []gidRef
	External    *gidRef `json:"external"`
	NumSubtasks int     `json:"num_subtasks"`
	URL         string  `json:"permalink_url"`
	Memberships []struct {
		Project gidRef `json:"project"`
		Section gidRef `json:"section"`
	} `json:"memberships"`
	subtasks []aTask
}

type aStory struct {
	GID     string  `json:"gid"`
	Text    string  `json:"text"`
	Subtype string  `json:"resource_subtype"`
	Created string  `json:"created_at"`
	By      *gidRef `json:"created_by"`
}

const taskFields = "name,notes,completed,modified_at,due_on,due_at,start_on,assignee.gid,tags.gid,external.gid,num_subtasks,permalink_url,memberships.project.gid,memberships.section.gid"

func taskQuery() url.Values { return url.Values{"opt_fields": {taskFields}} }

var commentMarker = regexp.MustCompile(`(?:\n*)\[axiom-comment\]: #(\S+)\s*$`)

func splitComment(text string) (string, string) {
	m := commentMarker.FindStringSubmatchIndex(text)
	if m == nil {
		return text, ""
	}
	return text[:m[0]], text[m[2]:m[3]]
}

func withMarker(text, key string) string {
	if strings.TrimSpace(text) == "" {
		return "[axiom-comment]: #" + key
	}
	return strings.TrimRight(text, "\n") + "\n\n[axiom-comment]: #" + key
}

// card gives a task as a card; board names its project when the task's
// memberships hold several.
func card(t aTask, board string, position float64) tracker.Card {
	c := tracker.Card{ID: t.GID, Board: board, Title: t.Name, Description: t.Notes, Assignees: []string{}, Labels: []string{}, Checklist: []tracker.CheckItem{},
		Position: position, Archived: t.Completed, Version: t.ModifiedAt, UpdatedAt: t.ModifiedAt, URL: t.URL}
	for _, m := range t.Memberships {
		if board == "" || m.Project.GID == board {
			c.Board, c.List = m.Project.GID, m.Section.GID
			break
		}
	}
	if t.External != nil {
		c.Key = t.External.GID
	}
	if t.Assignee != nil {
		c.Assignees = []string{t.Assignee.GID}
	}
	for _, g := range t.Tags {
		c.Labels = append(c.Labels, g.GID)
	}
	switch {
	case t.DueOn != nil:
		c.Due = *t.DueOn
	case t.DueAt != nil:
		c.Due = *t.DueAt
	}
	if t.StartOn != nil {
		c.Start = *t.StartOn
	}
	for _, st := range t.subtasks {
		c.Checklist = append(c.Checklist, tracker.CheckItem{ID: st.GID, Text: st.Name, Done: st.Completed})
	}
	return c
}

func reply(v any) (json.RawMessage, error) {
	raw, err := json.Marshal(v)
	return raw, err
}

func decode[T any](args json.RawMessage) (T, error) {
	var v T
	if len(args) > 0 {
		if err := json.Unmarshal(args, &v); err != nil {
			return v, connectors.Errorf(connectors.CodeInvalid, "the arguments are not valid: %v", err)
		}
	}
	return v, nil
}

func (s *Session) workspace(ctx context.Context) (string, error) {
	s.mu.Lock()
	ws := s.ws
	s.mu.Unlock()
	if ws != "" {
		return ws, nil
	}
	me, err := get[struct {
		Workspaces []gidRef `json:"workspaces"`
	}](s, ctx, "/users/me", url.Values{"opt_fields": {"workspaces.gid"}})
	if err != nil {
		return "", err
	}
	if len(me.Workspaces) == 0 {
		return "", connectors.Errorf(connectors.CodeInvalid, "the token's user has no workspace")
	}
	s.mu.Lock()
	s.ws = me.Workspaces[0].GID
	s.mu.Unlock()
	return me.Workspaces[0].GID, nil
}

// Call runs one tasks.tracker operation.
func (s *Session) Call(ctx adapter.Context, op string, args json.RawMessage) (json.RawMessage, error) {
	switch op {
	case "check":
		if _, err := get[aUser](s, ctx, "/users/me", url.Values{"opt_fields": {"name"}}); err != nil {
			return nil, err
		}
		return reply(map[string]any{"ok": true})
	case "board.list":
		in, err := decode[struct{ Archived bool }](args)
		if err != nil {
			return nil, err
		}
		ws, err := s.workspace(ctx)
		if err != nil {
			return nil, err
		}
		q := url.Values{"workspace": {ws}, "opt_fields": {"name,archived,permalink_url"}}
		if !in.Archived {
			q.Set("archived", "false")
		}
		ps, err := pages[struct {
			GID, Name string
			Archived  bool
			URL       string `json:"permalink_url"`
		}](s, ctx, "/projects", q)
		if err != nil {
			return nil, err
		}
		out := []tracker.Board{}
		for _, p := range ps {
			out = append(out, tracker.Board{ID: p.GID, Name: p.Name, URL: p.URL, Archived: p.Archived})
		}
		return reply(map[string]any{"boards": out})
	case "board.get":
		in, err := decode[struct{ ID string }](args)
		if err != nil {
			return nil, err
		}
		p, err := get[struct {
			GID, Name string
			Archived  bool
			URL       string  `json:"permalink_url"`
			Members   []aUser `json:"members"`
		}](s, ctx, "/projects/"+url.PathEscape(in.ID), url.Values{"opt_fields": {"name,archived,permalink_url,members.name,members.email"}})
		if err != nil {
			return nil, err
		}
		secs, err := pages[struct{ GID, Name string }](s, ctx, "/projects/"+url.PathEscape(in.ID)+"/sections", url.Values{"opt_fields": {"name"}})
		if err != nil {
			return nil, err
		}
		lists := []tracker.List{}
		for i, sec := range secs {
			lists = append(lists, tracker.List{ID: sec.GID, Name: sec.Name, Position: float64(i+1) * 1024})
		}
		ws, err := s.workspace(ctx)
		if err != nil {
			return nil, err
		}
		tags, err := pages[struct{ GID, Name, Color string }](s, ctx, "/workspaces/"+url.PathEscape(ws)+"/tags", url.Values{"opt_fields": {"name,color"}})
		if err != nil {
			return nil, err
		}
		labels := []tracker.Label{}
		for _, t := range tags {
			labels = append(labels, tracker.Label{ID: t.GID, Name: t.Name, Color: t.Color})
		}
		return reply(map[string]any{"board": tracker.Board{ID: p.GID, Name: p.Name, URL: p.URL, Archived: p.Archived}, "lists": lists, "labels": labels, "members": members(p.Members)})
	case "member.list":
		in, err := decode[struct{ Board string }](args)
		if err != nil {
			return nil, err
		}
		p, err := get[struct {
			Members []aUser `json:"members"`
		}](s, ctx, "/projects/"+url.PathEscape(in.Board), url.Values{"opt_fields": {"members.name,members.email"}})
		if err != nil {
			return nil, err
		}
		return reply(map[string]any{"members": members(p.Members)})
	case "card.list":
		return s.listCards(ctx, args)
	case "card.get":
		in, err := decode[struct{ ID string }](args)
		if err != nil {
			return nil, err
		}
		t, err := s.get(ctx, in.ID)
		if err != nil {
			return nil, err
		}
		return s.final(ctx, t)
	case "card.create":
		return s.create(ctx, args)
	case "card.update":
		return s.update(ctx, args)
	case "card.move":
		in, err := decode[struct {
			ID, List, Version string
			Position          *float64
		}](args)
		if err != nil {
			return nil, err
		}
		t, err := s.current(ctx, in.ID, in.Version)
		if err != nil {
			return nil, err
		}
		if err := s.place(ctx, t, in.List, in.Position); err != nil {
			return nil, err
		}
		return s.final(ctx, aTask{GID: in.ID})
	case "card.archive":
		in, err := decode[struct{ ID string }](args)
		if err != nil {
			return nil, err
		}
		t, err := s.get(ctx, in.ID)
		if err != nil {
			return nil, err
		}
		if !t.Completed {
			if _, err := s.call(ctx, http.MethodPut, "/tasks/"+url.PathEscape(in.ID), nil, map[string]any{"completed": true}); err != nil {
				return nil, err
			}
		}
		return s.final(ctx, aTask{GID: in.ID})
	case "comment.list":
		in, err := decode[struct{ Card string }](args)
		if err != nil {
			return nil, err
		}
		cs, err := s.comments(ctx, in.Card)
		if err != nil {
			return nil, err
		}
		return reply(map[string]any{"comments": cs})
	case "comment.create":
		return s.comment(ctx, args)
	}
	return nil, connectors.Errorf(connectors.CodeNotSupported, "tasks.asana has no operation %s", op)
}

func members(us []aUser) []tracker.Member {
	out := []tracker.Member{}
	for _, u := range us {
		out = append(out, tracker.Member{ID: u.GID, Name: u.Name, Username: u.Email, Email: u.Email})
	}
	return out
}

// get reads a task with its subtasks.
func (s *Session) get(ctx context.Context, id string) (aTask, error) {
	t, err := get[aTask](s, ctx, "/tasks/"+url.PathEscape(id), taskQuery())
	if err != nil {
		return t, err
	}
	if t.NumSubtasks > 0 {
		if t.subtasks, err = pages[aTask](s, ctx, "/tasks/"+url.PathEscape(id)+"/subtasks", url.Values{"opt_fields": {"name,completed"}}); err != nil {
			return t, err
		}
	}
	return t, nil
}

// current reads a task and refuses with conflict when it moved past
// version.
func (s *Session) current(ctx context.Context, id, version string) (aTask, error) {
	t, err := s.get(ctx, id)
	if err != nil {
		return t, err
	}
	if version != "" && t.ModifiedAt != version {
		return t, connectors.Errorf(connectors.CodeConflict, "the task changed in Asana since %s (now %s)", version, t.ModifiedAt)
	}
	return t, nil
}

// final reads a task again (with its position) and gives it as a card.
func (s *Session) final(ctx context.Context, t aTask) (json.RawMessage, error) {
	t, err := s.get(ctx, t.GID)
	if err != nil {
		return nil, err
	}
	board := ""
	if len(t.Memberships) > 0 {
		board = t.Memberships[0].Project.GID
	}
	pos := 0.0
	if board != "" {
		all, err := s.projectTasks(ctx, board)
		if err != nil {
			return nil, err
		}
		if i := slices.IndexFunc(all, func(x aTask) bool { return x.GID == t.GID }); i >= 0 {
			pos = float64(i+1) * 1024
		}
	}
	return reply(card(t, board, pos))
}

// projectTasks gives every top-level task of a project, completed ones
// too, in the project's order.
func (s *Session) projectTasks(ctx context.Context, project string) ([]aTask, error) {
	return pages[aTask](s, ctx, "/tasks", url.Values{"project": {project}, "opt_fields": {taskFields}})
}

// listCards pages through a project's tasks: the cursor is the index of
// the page's first task and Asana's offset, so positions run on.
func (s *Session) listCards(ctx context.Context, args json.RawMessage) (json.RawMessage, error) {
	in, err := decode[struct {
		Board, Cursor string
		Limit         int
		Archived      bool
	}](args)
	if err != nil {
		return nil, err
	}
	limit := in.Limit
	if limit <= 0 || limit > 100 {
		limit = 100
	}
	q := taskQuery()
	q.Set("project", in.Board)
	q.Set("limit", strconv.Itoa(limit))
	index := 0
	if in.Cursor != "" {
		n, off, ok := strings.Cut(in.Cursor, ":")
		i, err := strconv.Atoi(n)
		if !ok || err != nil {
			return nil, connectors.Errorf(connectors.CodeInvalid, "the cursor %q is not one card.list gave", in.Cursor)
		}
		index = i
		q.Set("offset", off)
	}
	env, err := s.call(ctx, http.MethodGet, "/tasks", q, nil)
	if err != nil {
		return nil, err
	}
	var ts []aTask
	if err := json.Unmarshal(env.Data, &ts); err != nil {
		return nil, connectors.Errorf(connectors.CodeUnavailable, "Asana's answer to the task list is not what it should be: %v", err)
	}
	out := []tracker.Card{}
	for i, t := range ts {
		if t.Completed && !in.Archived {
			continue
		}
		if t.NumSubtasks > 0 {
			if t.subtasks, err = pages[aTask](s, ctx, "/tasks/"+url.PathEscape(t.GID)+"/subtasks", url.Values{"opt_fields": {"name,completed"}}); err != nil {
				return nil, err
			}
		}
		out = append(out, card(t, in.Board, float64(index+i+1)*1024))
	}
	next := ""
	if env.NextPage != nil && env.NextPage.Offset != "" {
		next = strconv.Itoa(index+len(ts)) + ":" + env.NextPage.Offset
	}
	return reply(map[string]any{"cards": out, "cursor": next})
}

type fields struct {
	Title       *string              `json:"title"`
	Description *string              `json:"description"`
	Assignees   *[]string            `json:"assignees"`
	Due         *string              `json:"due"`
	Start       *string              `json:"start"`
	Labels      *[]string            `json:"labels"`
	Checklist   *[]tracker.CheckItem `json:"checklist"`
}

// date keeps the day of an RFC 3339 time or a date; "" clears it.
func date(v string) any {
	if v == "" {
		return nil
	}
	if len(v) > 10 {
		return v[:10]
	}
	return v
}

// body gives Asana's fields for ours (labels and the checklist are other
// requests).
func (f fields) body() map[string]any {
	b := map[string]any{}
	if f.Title != nil {
		b["name"] = *f.Title
	}
	if f.Description != nil {
		b["notes"] = *f.Description
	}
	if f.Assignees != nil {
		if len(*f.Assignees) > 0 {
			b["assignee"] = (*f.Assignees)[0]
		} else {
			b["assignee"] = nil
		}
	}
	if f.Due != nil {
		b["due_on"] = date(*f.Due)
	}
	if f.Start != nil {
		b["start_on"] = date(*f.Start)
	}
	return b
}

func (s *Session) create(ctx context.Context, args json.RawMessage) (json.RawMessage, error) {
	in, err := decode[struct {
		Key, Board, List string
		Position         *float64
		fields
	}](args)
	if err != nil {
		return nil, err
	}
	if in.Key == "" || in.List == "" || in.Board == "" {
		return nil, connectors.Errorf(connectors.CodeInvalid, "card.create needs a key, a board and a list")
	}
	if id, err := s.findTask(ctx, in.Board, in.Key); err != nil {
		return nil, err
	} else if id != "" {
		return s.final(ctx, aTask{GID: id})
	}
	body := in.fields.body()
	for k, v := range body {
		if v == nil {
			delete(body, k)
		}
	}
	if _, ok := body["name"]; !ok {
		body["name"] = ""
	}
	body["external"] = map[string]any{"gid": in.Key}
	body["memberships"] = []map[string]any{{"project": in.Board, "section": in.List}}
	env, err := s.call(ctx, http.MethodPost, "/tasks", nil, body)
	if err != nil {
		return nil, err
	}
	var t aTask
	if err := json.Unmarshal(env.Data, &t); err != nil {
		return nil, connectors.Errorf(connectors.CodeUnavailable, "Asana's answer to the create is not what it should be: %v", err)
	}
	s.mu.Lock()
	s.made[in.Key] = t.GID
	s.mu.Unlock()
	if in.Labels != nil {
		if err := s.setTags(ctx, t.GID, nil, *in.Labels); err != nil {
			return nil, err
		}
	}
	if in.Checklist != nil {
		if err := s.setSubtasks(ctx, t.GID, nil, *in.Checklist); err != nil {
			return nil, err
		}
	}
	if in.Position != nil {
		cur, err := s.get(ctx, t.GID)
		if err != nil {
			return nil, err
		}
		if err := s.place(ctx, cur, in.List, in.Position); err != nil {
			return nil, err
		}
	}
	return s.final(ctx, t)
}

// findTask gives the task made with key: one this session made, else one
// of the project whose external.gid is the key (completed ones too).
func (s *Session) findTask(ctx context.Context, board, key string) (string, error) {
	s.mu.Lock()
	id := s.made[key]
	s.mu.Unlock()
	if id != "" {
		return id, nil
	}
	all, err := s.projectTasks(ctx, board)
	if err != nil {
		return "", err
	}
	for _, t := range all {
		if t.External != nil && t.External.GID == key {
			s.mu.Lock()
			s.made[key] = t.GID
			s.mu.Unlock()
			return t.GID, nil
		}
	}
	return "", nil
}

func (s *Session) update(ctx context.Context, args json.RawMessage) (json.RawMessage, error) {
	in, err := decode[struct {
		ID, Version string
		Set         fields
	}](args)
	if err != nil {
		return nil, err
	}
	cur, err := s.current(ctx, in.ID, in.Version)
	if err != nil {
		return nil, err
	}
	if body := in.Set.body(); len(body) > 0 {
		if _, err := s.call(ctx, http.MethodPut, "/tasks/"+url.PathEscape(in.ID), nil, body); err != nil {
			return nil, err
		}
	}
	if in.Set.Labels != nil {
		have := []string{}
		for _, g := range cur.Tags {
			have = append(have, g.GID)
		}
		if err := s.setTags(ctx, in.ID, have, *in.Set.Labels); err != nil {
			return nil, err
		}
	}
	if in.Set.Checklist != nil {
		if err := s.setSubtasks(ctx, in.ID, cur.subtasks, *in.Set.Checklist); err != nil {
			return nil, err
		}
	}
	return s.final(ctx, aTask{GID: in.ID})
}

// setTags makes a task's tags want, by difference from have.
func (s *Session) setTags(ctx context.Context, id string, have, want []string) error {
	for _, g := range want {
		if !slices.Contains(have, g) {
			if _, err := s.call(ctx, http.MethodPost, "/tasks/"+url.PathEscape(id)+"/addTag", nil, map[string]any{"tag": g}); err != nil {
				return err
			}
		}
	}
	for _, g := range have {
		if !slices.Contains(want, g) {
			if _, err := s.call(ctx, http.MethodPost, "/tasks/"+url.PathEscape(id)+"/removeTag", nil, map[string]any{"tag": g}); err != nil {
				return err
			}
		}
	}
	return nil
}

// setSubtasks makes a task's subtasks hold items: changed ones are
// updated, missing ones deleted, new ones added after the others (Asana's
// own order for them).
func (s *Session) setSubtasks(ctx context.Context, id string, have []aTask, items []tracker.CheckItem) error {
	byID := map[string]aTask{}
	for _, t := range have {
		byID[t.GID] = t
	}
	keep := map[string]bool{}
	for _, it := range items {
		if old, ok := byID[it.ID]; ok && it.ID != "" {
			keep[it.ID] = true
			if old.Name != it.Text || old.Completed != it.Done {
				if _, err := s.call(ctx, http.MethodPut, "/tasks/"+url.PathEscape(it.ID), nil, map[string]any{"name": it.Text, "completed": it.Done}); err != nil {
					return err
				}
			}
			continue
		}
		if _, err := s.call(ctx, http.MethodPost, "/tasks/"+url.PathEscape(id)+"/subtasks", nil, map[string]any{"name": it.Text, "completed": it.Done}); err != nil {
			return err
		}
	}
	for _, t := range have {
		if !keep[t.GID] {
			if _, err := s.call(ctx, http.MethodDelete, "/tasks/"+url.PathEscape(t.GID), nil, nil); err != nil {
				return err
			}
		}
	}
	return nil
}

// place puts a task in a section of its project: before the section's
// first task past position, else after the section's last (without a
// position, at its end).
func (s *Session) place(ctx context.Context, t aTask, section string, position *float64) error {
	if len(t.Memberships) == 0 {
		return connectors.Errorf(connectors.CodeInvalid, "the task %s is in no project", t.GID)
	}
	all, err := s.projectTasks(ctx, t.Memberships[0].Project.GID)
	if err != nil {
		return err
	}
	body := map[string]any{"task": t.GID}
	last := ""
	for i, o := range all {
		if o.GID == t.GID || len(o.Memberships) == 0 || o.Memberships[0].Section.GID != section {
			continue
		}
		if position != nil && float64(i+1)*1024 > *position {
			body["insert_before"] = o.GID
			last = ""
			break
		}
		last = o.GID
	}
	if last != "" {
		body["insert_after"] = last
	}
	_, err = s.call(ctx, http.MethodPost, "/sections/"+url.PathEscape(section)+"/addTask", nil, body)
	return err
}

func comment(st aStory, card string) tracker.Comment {
	text, key := splitComment(st.Text)
	by := ""
	if st.By != nil {
		by = st.By.GID
	}
	return tracker.Comment{ID: st.GID, Key: key, Card: card, Author: by, Text: text, CreatedAt: st.Created}
}

// comments gives a task's comments (not Asana's system stories), oldest
// first.
func (s *Session) comments(ctx context.Context, id string) ([]tracker.Comment, error) {
	ss, err := pages[aStory](s, ctx, "/tasks/"+url.PathEscape(id)+"/stories", url.Values{"opt_fields": {"text,resource_subtype,created_at,created_by.gid"}})
	if err != nil {
		return nil, err
	}
	out := []tracker.Comment{}
	for _, st := range ss {
		if st.Subtype == "comment_added" {
			out = append(out, comment(st, id))
		}
	}
	return out, nil
}

func (s *Session) comment(ctx context.Context, args json.RawMessage) (json.RawMessage, error) {
	in, err := decode[struct{ Key, Card, Text string }](args)
	if err != nil {
		return nil, err
	}
	if in.Key == "" || in.Text == "" {
		return nil, connectors.Errorf(connectors.CodeInvalid, "comment.create needs a key and a text")
	}
	cs, err := s.comments(ctx, in.Card)
	if err != nil {
		return nil, err
	}
	for _, c := range cs {
		if c.Key == in.Key {
			return reply(c)
		}
	}
	env, err := s.call(ctx, http.MethodPost, "/tasks/"+url.PathEscape(in.Card)+"/stories", nil, map[string]any{"text": withMarker(in.Text, in.Key)})
	if err != nil {
		return nil, err
	}
	var st aStory
	if err := json.Unmarshal(env.Data, &st); err != nil {
		return nil, connectors.Errorf(connectors.CodeUnavailable, "Asana's answer to the comment is not what it should be: %v", err)
	}
	return reply(comment(st, in.Card))
}

// The fields of ours an Asana event's change names.
var asanaField = map[string]string{"name": "title", "notes": "description", "assignee": "assignees", "due_on": "due", "due_at": "due",
	"start_on": "start", "completed": "archived", "tags": "labels", "memberships": "list", "section": "list", "subtasks": "checklist"}

type aEvent struct {
	Action   string  `json:"action"`
	Type     string  `json:"type"`
	Created  string  `json:"created_at"`
	Resource gidRef  `json:"resource"`
	Parent   *gidRef `json:"parent"`
	Change   *struct {
		Field string `json:"field"`
	} `json:"change"`
}

// Watch polls every open project's event stream. The cursor holds each
// project's sync token; a project seen first starts from now (the import
// reads the rest), and a token Asana expired is a resync of the project.
func (s *Session) Watch(ctx adapter.Context, cursor json.RawMessage, emit func(adapter.Event) error) error {
	toks := map[string]string{}
	if len(cursor) > 0 {
		_ = json.Unmarshal(cursor, &toks)
	}
	for {
		if err := s.watchOnce(ctx, toks, emit); err != nil {
			if ce := connectors.AsError(err); ce == nil || !ce.Retry {
				return err
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(s.poll):
		}
	}
}

func (s *Session) watchOnce(ctx adapter.Context, toks map[string]string, emit func(adapter.Event) error) error {
	ws, err := s.workspace(ctx)
	if err != nil {
		return err
	}
	ps, err := pages[gidRef](s, ctx, "/projects", url.Values{"workspace": {ws}, "archived": {"false"}, "opt_fields": {"gid"}})
	if err != nil {
		return err
	}
	for _, p := range ps {
		if err := s.watchProject(ctx, p.GID, toks, emit); err != nil {
			return err
		}
	}
	return nil
}

func (s *Session) watchProject(ctx adapter.Context, project string, toks map[string]string, emit func(adapter.Event) error) error {
	for round := 0; round < 100; round++ {
		tok, known := toks[project]
		q := url.Values{"resource": {project}}
		if tok != "" {
			q.Set("sync", tok)
		}
		env, err := s.call(ctx, http.MethodGet, "/events", q, nil)
		if ce := connectors.AsError(err); ce != nil {
			i := strings.LastIndex(ce.Message, syncMark)
			if ce.Code != connectors.CodeConflict || i < 0 {
				return err
			}
			toks[project] = strings.TrimSuffix(ce.Message[i+len(syncMark):], "]")
			if !known {
				return nil // first sight: from now
			}
			return s.resync(ctx, project, toks, emit)
		}
		var evs []aEvent
		if err := json.Unmarshal(env.Data, &evs); err != nil {
			return connectors.Errorf(connectors.CodeUnavailable, "Asana's events are not what they should be: %v", err)
		}
		if err := s.report(ctx, project, tok, evs, env.Sync, toks, emit); err != nil {
			return err
		}
		if !env.HasMore {
			return nil
		}
	}
	return nil
}

// safe keeps an id to letters, digits, "_" and "-": ids end up in subjects
// and job ids, where a dot or a bar does not belong.
func safe(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			return r
		}
		return '_'
	}, s)
}

// cursorWith gives the cursor with project's token set.
func cursorWith(toks map[string]string, project, tok string) json.RawMessage {
	c := map[string]string{}
	for k, v := range toks {
		c[k] = v
	}
	c[project] = tok
	raw, _ := json.Marshal(c)
	return raw
}

// report turns a batch of events into card.changed and comment.created.
// Only the last carries the new sync token as the cursor (the earlier ones
// the old), so a restart in the middle reads the batch again and the event
// ids, made from the old token and the event's place, drop the repeats.
func (s *Session) report(ctx adapter.Context, project, tok string, evs []aEvent, next string, toks map[string]string, emit func(adapter.Event) error) error {
	versions := map[string]string{} // task gid → modified_at, read once a batch
	version := func(gid string) (string, error) {
		if v, ok := versions[gid]; ok {
			return v, nil
		}
		t, err := get[aTask](s, ctx, "/tasks/"+url.PathEscape(gid), url.Values{"opt_fields": {"modified_at"}})
		if ce := connectors.AsError(err); ce != nil && ce.Code == connectors.CodeNotFound {
			versions[gid] = ""
			return "", nil
		} else if err != nil {
			return "", err
		}
		versions[gid] = t.ModifiedAt
		return t.ModifiedAt, nil
	}
	type out struct {
		name    string
		id      string
		payload map[string]any
		at      string
	}
	var outs []out
	for i, e := range evs {
		id := "ev-" + safe(tok) + "-" + strconv.Itoa(i)
		switch {
		case e.Type == "story" && e.Action == "added" && e.Parent != nil:
			st, err := get[aStory](s, ctx, "/stories/"+url.PathEscape(e.Resource.GID), url.Values{"opt_fields": {"resource_subtype,created_at"}})
			if ce := connectors.AsError(err); ce != nil && ce.Code == connectors.CodeNotFound {
				continue
			} else if err != nil {
				return err
			}
			if st.Subtype != "comment_added" {
				continue
			}
			v, err := version(e.Parent.GID)
			if err != nil {
				return err
			}
			outs = append(outs, out{"comment.created", id, map[string]any{"id": id, "card": e.Parent.GID, "board": project, "comment": e.Resource.GID, "version": v, "createdAt": st.Created}, st.Created})
		case e.Type == "task" && e.Action != "deleted" && e.Action != "removed":
			gid, fields := e.Resource.GID, []string{}
			if e.Parent != nil { // a subtask: its task's checklist changed
				gid, fields = e.Parent.GID, []string{"checklist"}
			} else if e.Change != nil && asanaField[e.Change.Field] != "" {
				fields = []string{asanaField[e.Change.Field]}
			}
			v, err := version(gid)
			if err != nil {
				return err
			}
			if v == "" {
				continue
			}
			change := tracker.ChangeUpdated
			switch {
			case e.Action == "added" && e.Parent == nil:
				change = tracker.ChangeCreated
			case slices.Contains(fields, "list"):
				change = tracker.ChangeMoved
			case slices.Contains(fields, "archived"):
				change = tracker.ChangeArchived
			}
			outs = append(outs, out{"card.changed", id, map[string]any{"id": id, "card": gid, "board": project, "change": change, "version": v, "updatedAt": v, "fields": fields}, e.Created})
		}
	}
	for i, o := range outs {
		cur := cursorWith(toks, project, tok)
		if i == len(outs)-1 {
			cur = cursorWith(toks, project, next)
		}
		raw, _ := json.Marshal(o.payload)
		at, _ := time.Parse(time.RFC3339Nano, o.at)
		if err := emit(adapter.Event{Contract: tracker.Ref, Name: o.name, ID: o.id, Payload: raw, At: at, Cursor: cur}); err != nil {
			return err
		}
	}
	toks[project] = next
	return nil
}

// resync reports every task of the project as changed, after Asana expired
// the sync token: the ids hold the version, so a repeat is dropped.
func (s *Session) resync(ctx adapter.Context, project string, toks map[string]string, emit func(adapter.Event) error) error {
	all, err := s.projectTasks(ctx, project)
	if err != nil {
		return err
	}
	for i, t := range all {
		id := "rs-" + safe(t.GID) + "-" + safe(t.ModifiedAt)
		raw, _ := json.Marshal(map[string]any{"id": id, "card": t.GID, "board": project, "change": tracker.ChangeUpdated, "version": t.ModifiedAt, "updatedAt": t.ModifiedAt, "fields": []string{}})
		cur := cursorWith(toks, project, "")
		if i == len(all)-1 {
			cur = cursorWith(toks, project, toks[project])
		}
		at, _ := time.Parse(time.RFC3339Nano, t.ModifiedAt)
		if err := emit(adapter.Event{Contract: tracker.Ref, Name: "card.changed", ID: id, Payload: raw, At: at, Cursor: cur}); err != nil {
			return err
		}
	}
	return nil
}
