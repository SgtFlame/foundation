// Package linear is the tasks.linear connector type (forge 30o,
// documentation/Tasks.md › Built in forge 30o): tasks.tracker@1 on Linear's
// GraphQL API with a personal API key, so a project syncs with a Linear
// team (30h).
//
// A Linear team is the board and its workflow states are the lists. Where
// Linear differs from a Trello-like board:
//   - a card's version and updatedAt are the issue's updatedAt, and a write
//     given a version reads the issue first and refuses with conflict when
//     it moved on;
//   - the key card.create and comment.create take makes the new entity's
//     id (Linear lets a client choose it): a UUID derived from the key, so
//     a retry finds the entity it made. The key is also kept in the text as
//     a hidden Markdown reference line ("[axiom-task]: #<key>") so reads
//     give it back;
//   - a position is the issue's sortOrder (smaller first);
//   - archived is archivedAt; card.list leaves archived issues out unless
//     asked for them;
//   - Linear has no start date and no checklist on an issue: both are left
//     out (a checklist is returned empty and ignored on write), and only
//     the first assignee syncs.
//
// Changes are polled: Watch reads each team's issues updated since the
// last it saw and its comments created since, newest first, and reports
// them oldest first. Linear's rate limit answers rateLimited.
package linear

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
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
const TypeID = "tasks.linear"

// API is Linear's API root.
const API = "https://api.linear.app"

// SettingsSchema is tasks.linear's settings.
const SettingsSchema = `{"type":"object","properties":{
  "apiKey":{"type":"secret","title":"API key","description":"A personal API key from Linear's settings (Account › Security & access › Personal API keys)"},
  "pollSeconds":{"type":"integer","title":"Poll every","description":"Seconds between reads of the teams' changes; 20 when left out","minimum":5,"maximum":3600}},
  "required":["apiKey"]}`

// Type is tasks.linear.
func Type() connectors.Type {
	return connectors.Type{
		ID: TypeID, Contracts: []string{tracker.Ref}, Source: connectors.SourceBuiltin, Settings: json.RawMessage(SettingsSchema),
		Meta: connectors.Meta{Title: "Linear", Description: "Syncs tasks with Linear teams through Linear's GraphQL API with a personal API key: implements tasks.tracker@1 with teams as boards, workflow states as lists, issues (with their assignee, labels and due date) and comments, and polls each team for changes.", Tags: []string{"tasks", "tracker", "linear", "issues"}},
	}
}

// Settings are a connection's settings, resolved.
type Settings struct {
	APIKey      string `json:"apiKey"`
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

// Session is one connection's Linear account.
type Session struct {
	c    providers.Client
	poll time.Duration
	mu   sync.Mutex
}

// New opens a session from settings.
func New(st Settings, o Options) (*Session, error) {
	if st.APIKey == "" {
		return nil, connectors.Errorf(connectors.CodeInvalid, "the API key is required")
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
	key := st.APIKey
	return &Session{poll: poll, c: providers.Client{Base: base, HTTP: hc, Message: message,
		Auth: func(r *http.Request) { r.Header.Set("Authorization", key) }}}, nil
}

// message reads Linear's error body: the first error's type and message,
// as "type|message" (mapError reads both).
func message(body []byte) string {
	var e struct {
		Errors []struct {
			Message    string
			Extensions struct{ Type string }
		}
	}
	if json.Unmarshal(body, &e) != nil || len(e.Errors) == 0 {
		s := strings.TrimSpace(string(body))
		if len(s) > 200 {
			s = s[:200]
		}
		return s
	}
	return e.Errors[0].Extensions.Type + "|" + e.Errors[0].Message
}

// Close closes nothing.
func (s *Session) Close() error { return nil }

// mapError turns Linear's error type and message into a connector error.
func mapError(typ, msg string) *connectors.Error {
	l := strings.ToLower(typ + " " + msg)
	code := connectors.CodeInvalid
	retry := int64(0)
	switch {
	case strings.Contains(l, "authentication") || strings.Contains(l, "forbidden"):
		code = connectors.CodeAuth
	case strings.Contains(l, "ratelimited") || strings.Contains(l, "rate limit"):
		code, retry = connectors.CodeRateLimited, 60_000
	case strings.Contains(l, "not found") || strings.Contains(l, "must be a uuid"):
		code = connectors.CodeNotFound
	case strings.Contains(l, "already exists"):
		code = connectors.CodeConflict
	}
	ce := connectors.Errorf(code, "Linear: %s", msg)
	if ce != nil {
		ce.RetryAfterMs = retry
	}
	return ce
}

var httpError = regexp.MustCompile(`^POST /graphql: \d+ (.*)\|(.*)$`)

// gql sends one named operation and decodes its data into out.
func (s *Session) gql(ctx context.Context, op, query string, vars map[string]any, out any) error {
	var res struct {
		Data   json.RawMessage
		Errors []struct {
			Message    string
			Extensions struct{ Type string }
		}
	}
	h, err := s.c.Do(ctx, http.MethodPost, "/graphql", nil, map[string]any{"operationName": op, "query": query, "variables": vars}, &res)
	if ce := connectors.AsError(err); ce != nil {
		if m := httpError.FindStringSubmatch(ce.Message); m != nil {
			me := mapError(m[1], m[2])
			if me.Code == connectors.CodeRateLimited && h != nil {
				if n, err := strconv.Atoi(h.Get("Retry-After")); err == nil && n > 0 {
					me.RetryAfterMs = int64(n) * 1000
				}
			}
			return me
		}
		return err
	} else if err != nil {
		return err
	}
	if len(res.Errors) > 0 {
		return mapError(res.Errors[0].Extensions.Type, res.Errors[0].Message)
	}
	if out != nil && len(res.Data) > 0 {
		if err := json.Unmarshal(res.Data, out); err != nil {
			return connectors.Errorf(connectors.CodeUnavailable, "Linear's answer to %s is not what it should be: %v", op, err)
		}
	}
	return nil
}

// Linear's shapes.
type id struct {
	ID string `json:"id"`
}

type connection[T any] struct {
	Nodes    []T `json:"nodes"`
	PageInfo struct {
		HasNextPage bool   `json:"hasNextPage"`
		EndCursor   string `json:"endCursor"`
	} `json:"pageInfo"`
}

type lIssue struct {
	ID          string               `json:"id"`
	Title       string               `json:"title"`
	Description *string              `json:"description"`
	DueDate     *string              `json:"dueDate"`
	SortOrder   float64              `json:"sortOrder"`
	CreatedAt   string               `json:"createdAt"`
	UpdatedAt   string               `json:"updatedAt"`
	ArchivedAt  *string              `json:"archivedAt"`
	URL         string               `json:"url"`
	State       id                   `json:"state"`
	Team        id                   `json:"team"`
	Assignee    *id                  `json:"assignee"`
	Labels      struct{ Nodes []id } `json:"labels"`
}

type lComment struct {
	ID        string `json:"id"`
	Body      string `json:"body"`
	CreatedAt string `json:"createdAt"`
	User      *id    `json:"user"`
	Issue     id     `json:"issue"`
}

const issueFields = `id title description dueDate sortOrder createdAt updatedAt archivedAt url state { id } team { id } assignee { id } labels { nodes { id } }`
const commentFields = `id body createdAt user { id } issue { id }`

var (
	taskMarker    = regexp.MustCompile(`(?:\n*)\[axiom-task\]: #(\S+)\s*$`)
	commentMarker = regexp.MustCompile(`(?:\n*)\[axiom-comment\]: #(\S+)\s*$`)
)

func split(re *regexp.Regexp, text string) (string, string) {
	m := re.FindStringSubmatchIndex(text)
	if m == nil {
		return text, ""
	}
	return text[:m[0]], text[m[2]:m[3]]
}

func withMarker(text, name, key string) string {
	if key == "" {
		return text
	}
	if strings.TrimSpace(text) == "" {
		return "[" + name + "]: #" + key
	}
	return strings.TrimRight(text, "\n") + "\n\n[" + name + "]: #" + key
}

// uuidFor makes the id of the entity made with key: the same key, the
// same UUID (version 4 bits set, as Linear checks).
func uuidFor(kind, key string) string {
	h := sha256.Sum256([]byte(kind + ":" + key))
	b := h[:16]
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func card(i lIssue) tracker.Card {
	desc, key := "", ""
	if i.Description != nil {
		desc, key = split(taskMarker, *i.Description)
	}
	c := tracker.Card{ID: i.ID, Key: key, Board: i.Team.ID, List: i.State.ID, Title: i.Title, Description: desc, Assignees: []string{}, Labels: []string{},
		Checklist: []tracker.CheckItem{}, Position: i.SortOrder, Archived: i.ArchivedAt != nil, Version: i.UpdatedAt, UpdatedAt: i.UpdatedAt, URL: i.URL}
	if i.Assignee != nil {
		c.Assignees = []string{i.Assignee.ID}
	}
	if i.DueDate != nil {
		c.Due = *i.DueDate
	}
	for _, l := range i.Labels.Nodes {
		c.Labels = append(c.Labels, l.ID)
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

// Call runs one tasks.tracker operation.
func (s *Session) Call(ctx adapter.Context, op string, args json.RawMessage) (json.RawMessage, error) {
	switch op {
	case "check":
		var d struct{ Viewer id }
		if err := s.gql(ctx, "Viewer", `query Viewer { viewer { id name } }`, nil, &d); err != nil {
			return nil, err
		}
		return reply(map[string]any{"ok": true})
	case "board.list":
		var out []tracker.Board
		after := ""
		for {
			var d struct {
				Teams connection[struct{ ID, Name string }] `json:"teams"`
			}
			if err := s.gql(ctx, "Teams", `query Teams($first: Int, $after: String) { teams(first: $first, after: $after) { nodes { id name key } pageInfo { hasNextPage endCursor } } }`,
				map[string]any{"first": 50, "after": nilIf(after)}, &d); err != nil {
				return nil, err
			}
			for _, t := range d.Teams.Nodes {
				out = append(out, tracker.Board{ID: t.ID, Name: t.Name})
			}
			if !d.Teams.PageInfo.HasNextPage {
				break
			}
			after = d.Teams.PageInfo.EndCursor
		}
		if out == nil {
			out = []tracker.Board{}
		}
		return reply(map[string]any{"boards": out})
	case "board.get":
		in, err := decode[struct{ ID string }](args)
		if err != nil {
			return nil, err
		}
		t, err := s.team(ctx, in.ID)
		if err != nil {
			return nil, err
		}
		lists := []tracker.List{}
		for _, st := range t.States.Nodes {
			lists = append(lists, tracker.List{ID: st.ID, Name: st.Name, Position: st.Position})
		}
		slices.SortStableFunc(lists, func(a, b tracker.List) int {
			switch {
			case a.Position < b.Position:
				return -1
			case a.Position > b.Position:
				return 1
			}
			return 0
		})
		labels := []tracker.Label{}
		for _, l := range t.Labels.Nodes {
			labels = append(labels, tracker.Label{ID: l.ID, Name: l.Name, Color: l.Color})
		}
		return reply(map[string]any{"board": tracker.Board{ID: t.ID, Name: t.Name}, "lists": lists, "labels": labels, "members": t.members()})
	case "member.list":
		in, err := decode[struct{ Board string }](args)
		if err != nil {
			return nil, err
		}
		t, err := s.team(ctx, in.Board)
		if err != nil {
			return nil, err
		}
		return reply(map[string]any{"members": t.members()})
	case "card.list":
		return s.listCards(ctx, args)
	case "card.get":
		in, err := decode[struct{ ID string }](args)
		if err != nil {
			return nil, err
		}
		i, err := s.get(ctx, in.ID)
		if err != nil {
			return nil, err
		}
		return reply(card(i))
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
		if _, err := s.current(ctx, in.ID, in.Version); err != nil {
			return nil, err
		}
		input := map[string]any{"stateId": in.List}
		if in.Position != nil {
			input["sortOrder"] = *in.Position
		}
		i, err := s.write(ctx, in.ID, input)
		if err != nil {
			return nil, err
		}
		return reply(card(i))
	case "card.archive":
		in, err := decode[struct{ ID string }](args)
		if err != nil {
			return nil, err
		}
		i, err := s.get(ctx, in.ID)
		if err != nil {
			return nil, err
		}
		if i.ArchivedAt == nil {
			var d struct {
				IssueArchive struct{ Entity lIssue } `json:"issueArchive"`
			}
			if err := s.gql(ctx, "IssueArchive", `mutation IssueArchive($id: String!) { issueArchive(id: $id) { success entity { `+issueFields+` } } }`, map[string]any{"id": in.ID}, &d); err != nil {
				return nil, err
			}
			i = d.IssueArchive.Entity
		}
		return reply(card(i))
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
	return nil, connectors.Errorf(connectors.CodeNotSupported, "tasks.linear has no operation %s", op)
}

func nilIf(s string) any {
	if s == "" {
		return nil
	}
	return s
}

type lTeam struct {
	ID, Name string
	States   struct {
		Nodes []struct {
			ID, Name string
			Position float64
		}
	}
	Labels struct {
		Nodes []struct{ ID, Name, Color string }
	}
	Members struct {
		Nodes []struct{ ID, Name, DisplayName, Email string }
	}
}

func (t lTeam) members() []tracker.Member {
	out := []tracker.Member{}
	for _, m := range t.Members.Nodes {
		out = append(out, tracker.Member{ID: m.ID, Name: m.Name, Username: m.DisplayName, Email: m.Email})
	}
	return out
}

func (s *Session) team(ctx context.Context, teamID string) (lTeam, error) {
	var d struct{ Team lTeam }
	err := s.gql(ctx, "Team", `query Team($id: String!) { team(id: $id) { id name key states { nodes { id name position type } } labels { nodes { id name color } } members { nodes { id name displayName email } } } }`,
		map[string]any{"id": teamID}, &d)
	return d.Team, err
}

func (s *Session) get(ctx context.Context, issueID string) (lIssue, error) {
	var d struct{ Issue *lIssue }
	if err := s.gql(ctx, "Issue", `query Issue($id: String!) { issue(id: $id) { `+issueFields+` } }`, map[string]any{"id": issueID}, &d); err != nil {
		return lIssue{}, err
	}
	if d.Issue == nil {
		return lIssue{}, connectors.Errorf(connectors.CodeNotFound, "Linear: Entity not found: Issue")
	}
	return *d.Issue, nil
}

// current reads an issue and refuses with conflict when it moved past
// version.
func (s *Session) current(ctx context.Context, issueID, version string) (lIssue, error) {
	i, err := s.get(ctx, issueID)
	if err != nil {
		return i, err
	}
	if version != "" && i.UpdatedAt != version {
		return i, connectors.Errorf(connectors.CodeConflict, "the issue changed in Linear since %s (now %s)", version, i.UpdatedAt)
	}
	return i, nil
}

func (s *Session) write(ctx context.Context, issueID string, input map[string]any) (lIssue, error) {
	var d struct {
		IssueUpdate struct{ Issue lIssue } `json:"issueUpdate"`
	}
	err := s.gql(ctx, "IssueUpdate", `mutation IssueUpdate($id: String!, $input: IssueUpdateInput!) { issueUpdate(id: $id, input: $input) { success issue { `+issueFields+` } } }`,
		map[string]any{"id": issueID, "input": input}, &d)
	return d.IssueUpdate.Issue, err
}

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
	var d struct {
		Issues connection[lIssue] `json:"issues"`
	}
	if err := s.gql(ctx, "Issues", `query Issues($team: ID!, $first: Int, $after: String, $archived: Boolean) { issues(first: $first, after: $after, includeArchived: $archived, filter: { team: { id: { eq: $team } } }) { nodes { `+issueFields+` } pageInfo { hasNextPage endCursor } } }`,
		map[string]any{"team": in.Board, "first": limit, "after": nilIf(in.Cursor), "archived": in.Archived}, &d); err != nil {
		return nil, err
	}
	out := []tracker.Card{}
	for _, i := range d.Issues.Nodes {
		out = append(out, card(i))
	}
	next := ""
	if d.Issues.PageInfo.HasNextPage {
		next = d.Issues.PageInfo.EndCursor
	}
	return reply(map[string]any{"cards": out, "cursor": next})
}

type fields struct {
	Title       *string   `json:"title"`
	Description *string   `json:"description"`
	Assignees   *[]string `json:"assignees"`
	Due         *string   `json:"due"`
	Labels      *[]string `json:"labels"`
}

// input gives Linear's fields for ours; the description keeps key's marker.
func (f fields) input(key string) map[string]any {
	b := map[string]any{}
	if f.Title != nil {
		b["title"] = *f.Title
	}
	if f.Description != nil {
		b["description"] = withMarker(*f.Description, "axiom-task", key)
	}
	if f.Assignees != nil {
		if len(*f.Assignees) > 0 {
			b["assigneeId"] = (*f.Assignees)[0]
		} else {
			b["assigneeId"] = nil
		}
	}
	if f.Due != nil {
		switch {
		case *f.Due == "":
			b["dueDate"] = nil
		case len(*f.Due) > 10:
			b["dueDate"] = (*f.Due)[:10]
		default:
			b["dueDate"] = *f.Due
		}
	}
	if f.Labels != nil {
		b["labelIds"] = *f.Labels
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
	want := uuidFor("task", in.Key)
	if i, err := s.get(ctx, want); err == nil {
		return reply(card(i))
	} else if ce := connectors.AsError(err); ce == nil || ce.Code != connectors.CodeNotFound {
		return nil, err
	}
	desc := ""
	if in.Description != nil {
		desc = *in.Description
	}
	in.Description = &desc
	input := in.fields.input(in.Key)
	input["id"], input["teamId"], input["stateId"] = want, in.Board, in.List
	if in.Position != nil {
		input["sortOrder"] = *in.Position
	}
	var d struct {
		IssueCreate struct{ Issue lIssue } `json:"issueCreate"`
	}
	err = s.gql(ctx, "IssueCreate", `mutation IssueCreate($input: IssueCreateInput!) { issueCreate(input: $input) { success issue { `+issueFields+` } } }`, map[string]any{"input": input}, &d)
	if ce := connectors.AsError(err); ce != nil && ce.Code == connectors.CodeConflict { // another session made it first
		i, err := s.get(ctx, want)
		if err != nil {
			return nil, err
		}
		return reply(card(i))
	} else if err != nil {
		return nil, err
	}
	return reply(card(d.IssueCreate.Issue))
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
	key := ""
	if cur.Description != nil {
		_, key = split(taskMarker, *cur.Description)
	}
	input := in.Set.input(key)
	if len(input) == 0 {
		return reply(card(cur))
	}
	i, err := s.write(ctx, in.ID, input)
	if err != nil {
		return nil, err
	}
	return reply(card(i))
}

func comment(c lComment) tracker.Comment {
	text, key := split(commentMarker, c.Body)
	by := ""
	if c.User != nil {
		by = c.User.ID
	}
	return tracker.Comment{ID: c.ID, Key: key, Card: c.Issue.ID, Author: by, Text: text, CreatedAt: c.CreatedAt}
}

func (s *Session) comments(ctx context.Context, issueID string) ([]tracker.Comment, error) {
	out := []tracker.Comment{}
	after := ""
	for {
		var d struct {
			Issue struct{ Comments connection[lComment] }
		}
		if err := s.gql(ctx, "Comments", `query Comments($id: String!, $first: Int, $after: String) { issue(id: $id) { id comments(first: $first, after: $after) { nodes { `+commentFields+` } pageInfo { hasNextPage endCursor } } } }`,
			map[string]any{"id": issueID, "first": 100, "after": nilIf(after)}, &d); err != nil {
			return nil, err
		}
		for _, c := range d.Issue.Comments.Nodes {
			out = append(out, comment(c))
		}
		if !d.Issue.Comments.PageInfo.HasNextPage {
			return out, nil
		}
		after = d.Issue.Comments.PageInfo.EndCursor
	}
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
	var d struct {
		CommentCreate struct{ Comment lComment } `json:"commentCreate"`
	}
	input := map[string]any{"id": uuidFor("comment", in.Key), "issueId": in.Card, "body": withMarker(in.Text, "axiom-comment", in.Key)}
	if err := s.gql(ctx, "CommentCreate", `mutation CommentCreate($input: CommentCreateInput!) { commentCreate(input: $input) { success comment { `+commentFields+` } } }`, map[string]any{"input": input}, &d); err != nil {
		return nil, err
	}
	return reply(comment(d.CommentCreate.Comment))
}

// safe keeps an id to letters, digits, "_" and "-": event ids end up in
// subjects and job ids.
func safe(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			return r
		}
		return '_'
	}, s)
}

// seen is a team's cursor: the newest issue updatedAt and comment
// createdAt Watch has reported.
type seen struct {
	Issues   string `json:"i"`
	Comments string `json:"c"`
}

// Watch polls every team's changes. A team seen first starts at its newest
// issue and comment, so a new connection reports what happens from now;
// the import reads the rest.
func (s *Session) Watch(ctx adapter.Context, cursor json.RawMessage, emit func(adapter.Event) error) error {
	last := map[string]seen{}
	if len(cursor) > 0 {
		_ = json.Unmarshal(cursor, &last)
	}
	for {
		if err := s.watchOnce(ctx, last, emit); err != nil {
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

func (s *Session) watchOnce(ctx adapter.Context, last map[string]seen, emit func(adapter.Event) error) error {
	var d struct {
		Teams connection[id] `json:"teams"`
	}
	if err := s.gql(ctx, "Teams", `query Teams($first: Int, $after: String) { teams(first: $first, after: $after) { nodes { id } pageInfo { hasNextPage endCursor } } }`,
		map[string]any{"first": 100, "after": nil}, &d); err != nil {
		return err
	}
	for _, t := range d.Teams.Nodes {
		cur, ok := last[t.ID]
		if !ok {
			var err error
			if cur, err = s.newest(ctx, t.ID); err != nil {
				return err
			}
			last[t.ID] = cur
			continue
		}
		if err := s.watchTeam(ctx, t.ID, cur, last, emit); err != nil {
			return err
		}
	}
	return nil
}

func cursorJSON(last map[string]seen) json.RawMessage {
	raw, _ := json.Marshal(last)
	return raw
}

func (s *Session) newest(ctx context.Context, team string) (seen, error) {
	var cur seen
	var d struct {
		Issues connection[lIssue] `json:"issues"`
	}
	if err := s.gql(ctx, "Changed", changedQuery, map[string]any{"team": team, "first": 1, "since": nil, "after": nil}, &d); err != nil {
		return cur, err
	}
	if len(d.Issues.Nodes) > 0 {
		cur.Issues = d.Issues.Nodes[0].UpdatedAt
	}
	cs, err := s.newComments(ctx, team, "")
	if err != nil {
		return cur, err
	}
	for _, c := range cs {
		if c.CreatedAt > cur.Comments {
			cur.Comments = c.CreatedAt
		}
	}
	return cur, nil
}

const changedQuery = `query Changed($team: ID!, $first: Int, $after: String, $since: DateTimeOrDuration) { issues(first: $first, after: $after, includeArchived: true, orderBy: updatedAt, filter: { team: { id: { eq: $team } }, updatedAt: { gt: $since } }) { nodes { ` + issueFields + ` } pageInfo { hasNextPage endCursor } } }`

func (s *Session) newComments(ctx context.Context, team, since string) ([]lComment, error) {
	var out []lComment
	after := ""
	for {
		var d struct {
			Comments connection[lComment] `json:"comments"`
		}
		if err := s.gql(ctx, "NewComments", `query NewComments($team: ID!, $first: Int, $after: String, $since: DateTimeOrDuration) { comments(first: $first, after: $after, filter: { createdAt: { gt: $since }, issue: { team: { id: { eq: $team } } } }) { nodes { `+commentFields+` } pageInfo { hasNextPage endCursor } } }`,
			map[string]any{"team": team, "first": 100, "after": nilIf(after), "since": nilIf(since)}, &d); err != nil {
			return nil, err
		}
		out = append(out, d.Comments.Nodes...)
		if !d.Comments.PageInfo.HasNextPage {
			slices.SortStableFunc(out, func(a, b lComment) int { return strings.Compare(a.CreatedAt, b.CreatedAt) })
			return out, nil
		}
		after = d.Comments.PageInfo.EndCursor
	}
}

func (s *Session) watchTeam(ctx adapter.Context, team string, cur seen, last map[string]seen, emit func(adapter.Event) error) error {
	var issues []lIssue
	after := ""
	for {
		var d struct {
			Issues connection[lIssue] `json:"issues"`
		}
		if err := s.gql(ctx, "Changed", changedQuery, map[string]any{"team": team, "first": 100, "after": nilIf(after), "since": cur.Issues}, &d); err != nil {
			return err
		}
		issues = append(issues, d.Issues.Nodes...)
		if !d.Issues.PageInfo.HasNextPage {
			break
		}
		after = d.Issues.PageInfo.EndCursor
	}
	slices.SortStableFunc(issues, func(a, b lIssue) int { return strings.Compare(a.UpdatedAt, b.UpdatedAt) })
	for _, i := range issues {
		change := tracker.ChangeUpdated
		switch {
		case i.ArchivedAt != nil:
			change = tracker.ChangeArchived
		case i.CreatedAt > cur.Issues:
			change = tracker.ChangeCreated
		}
		eid := "is-" + safe(i.ID) + "-" + safe(i.UpdatedAt)
		raw, _ := json.Marshal(map[string]any{"id": eid, "card": i.ID, "board": team, "change": change, "version": i.UpdatedAt, "updatedAt": i.UpdatedAt, "fields": []string{}})
		at, _ := time.Parse(time.RFC3339Nano, i.UpdatedAt)
		next := last[team]
		next.Issues = i.UpdatedAt
		last[team] = next
		if err := emit(adapter.Event{Contract: tracker.Ref, Name: "card.changed", ID: eid, Payload: raw, At: at, Cursor: cursorJSON(last)}); err != nil {
			return err
		}
	}
	cs, err := s.newComments(ctx, team, cur.Comments)
	if err != nil {
		return err
	}
	versions := map[string]string{}
	for _, c := range cs {
		v, ok := versions[c.Issue.ID]
		if !ok {
			is, err := s.get(ctx, c.Issue.ID)
			if err != nil {
				return err
			}
			v = is.UpdatedAt
			versions[c.Issue.ID] = v
		}
		eid := "cm-" + safe(c.ID)
		raw, _ := json.Marshal(map[string]any{"id": eid, "card": c.Issue.ID, "board": team, "comment": c.ID, "version": v, "createdAt": c.CreatedAt})
		at, _ := time.Parse(time.RFC3339Nano, c.CreatedAt)
		next := last[team]
		next.Comments = c.CreatedAt
		last[team] = next
		if err := emit(adapter.Event{Contract: tracker.Ref, Name: "comment.created", ID: eid, Payload: raw, At: at, Cursor: cursorJSON(last)}); err != nil {
			return err
		}
	}
	return nil
}
