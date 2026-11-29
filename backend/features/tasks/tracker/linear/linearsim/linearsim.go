// Package linearsim is a small Linear API in memory, written from Linear's
// GraphQL reference (forge 30o): the operations the tasks.linear type
// sends, answered with Linear's `{data}` and `{errors}` bodies, relay
// pagination (`nodes`, `pageInfo`), `updatedAt` stamps, ids a client may
// choose on create, and its error types. The cassette in ../testdata is
// written from it (until a real workspace records one, deferred to Dec 15).
//
// The simulator dispatches on the request's operationName and reads its
// variables; it does not parse the query text, so a malformed query is
// only found by a real recording.
//
// The clock starts at 2026-11-27T10:00:00Z and moves one second per
// change, and ids are made in order, so a run against a fresh server
// writes the same cassette every time.
package linearsim

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Start is the simulated clock's first time.
var Start = time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)

// Key is the API key the simulator accepts.
const Key = "lin_api_good"

// Team is a seeded team.
type Team struct {
	Name    string
	States  []string // workflow state names, in order
	Labels  []string
	Members []string // names beside the key's user
	Issues  int      // spread over the states, named "Issue <n>"
}

type state struct {
	ID, Name string
	Position float64
	Type     string
}

type issue struct {
	ID, Identifier, Title, Description string
	DueDate                            string
	Assignee, State, Team              string
	Labels                             []string
	SortOrder                          float64
	CreatedAt, UpdatedAt, ArchivedAt   string
}

type comment struct {
	ID, Issue, Body, User, CreatedAt string
}

type team struct {
	ID, Name, Key string
	States        []state
	Labels        []string // label ids
	Members       []string // user ids
	n             int
}

// Server is the simulated API.
type Server struct {
	mu       sync.Mutex
	n        int
	clock    time.Time
	users    map[string]string // id → name
	me       string
	teams    map[string]*team
	order    []string
	labels   map[string][2]string // id → name, color
	issues   map[string]*issue
	issueIDs []string
	comments []*comment
	throttle int
	// Requests counts the requests served, for tests.
	Requests int
}

// New makes an empty server whose key belongs to Ada Lovelace.
func New() *Server {
	s := &Server{clock: Start, users: map[string]string{}, teams: map[string]*team{}, labels: map[string][2]string{}, issues: map[string]*issue{}}
	s.me = s.id()
	s.users[s.me] = "Ada Lovelace"
	return s
}

func (s *Server) id() string {
	s.n++
	return fmt.Sprintf("%08x-0000-4000-8000-%012x", 0x5eed0000+s.n, s.n)
}

func (s *Server) tick() string {
	s.clock = s.clock.Add(time.Second)
	return s.clock.Format("2006-01-02T15:04:05.000Z")
}

// Seed makes a team; it gives its id and its states' ids.
func (s *Server) Seed(t Team) (string, []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tm := &team{ID: s.id(), Name: t.Name, Key: strings.ToUpper(t.Name[:min(3, len(t.Name))]), Members: []string{s.me}}
	s.teams[tm.ID] = tm
	s.order = append(s.order, tm.ID)
	var states []string
	for i, name := range t.States {
		typ := "started"
		switch {
		case i == 0:
			typ = "unstarted"
		case i == len(t.States)-1:
			typ = "completed"
		}
		st := state{ID: s.id(), Name: name, Position: float64(i + 1), Type: typ}
		tm.States = append(tm.States, st)
		states = append(states, st.ID)
	}
	for _, name := range t.Labels {
		g := s.id()
		s.labels[g] = [2]string{name, "#4cb782"}
		tm.Labels = append(tm.Labels, g)
	}
	for _, name := range t.Members {
		g := s.id()
		s.users[g] = name
		tm.Members = append(tm.Members, g)
	}
	for i := 1; i <= t.Issues && len(states) > 0; i++ {
		s.newIssue(tm, "", fmt.Sprintf("Issue %d", i), states[(i-1)%len(states)])
	}
	return tm.ID, states
}

func (s *Server) newIssue(tm *team, id, title, st string) *issue {
	if id == "" {
		id = s.id()
	}
	tm.n++
	at := s.tick()
	is := &issue{ID: id, Identifier: fmt.Sprintf("%s-%d", tm.Key, tm.n), Title: title, Team: tm.ID, State: st, SortOrder: float64(tm.n) * 1000, CreatedAt: at, UpdatedAt: at}
	s.issues[id] = is
	s.issueIDs = append(s.issueIDs, id)
	return is
}

// Issue is an issue as Issues gives it, for tests.
type Issue struct{ ID, Title, Description, State, UpdatedAt string }

// Issues gives a team's issues, archived ones left out, in the order made.
func (s *Server) Issues(teamID string) []Issue {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Issue
	for _, g := range s.issueIDs {
		if is := s.issues[g]; is.Team == teamID && is.ArchivedAt == "" {
			out = append(out, Issue{ID: is.ID, Title: is.Title, Description: is.Description, State: is.State, UpdatedAt: is.UpdatedAt})
		}
	}
	return out
}

// Change changes an issue as someone in Linear would (title, description,
// state); it gives its new updatedAt.
func (s *Server) Change(id string, set map[string]any) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	is := s.issues[id]
	if is == nil {
		return ""
	}
	s.apply(is, set)
	return is.UpdatedAt
}

// Throttle answers the next n requests as rate limited.
func (s *Server) Throttle(n int) {
	s.mu.Lock()
	s.throttle = n
	s.mu.Unlock()
}

func (s *Server) apply(is *issue, in map[string]any) {
	for k, v := range in {
		switch k {
		case "title":
			is.Title = str(v)
		case "description":
			is.Description = str(v)
		case "dueDate":
			is.DueDate = str(v)
		case "assigneeId":
			is.Assignee = str(v)
		case "stateId":
			is.State = str(v)
		case "sortOrder":
			is.SortOrder, _ = v.(float64)
		case "labelIds":
			is.Labels = nil
			if l, ok := v.([]any); ok {
				for _, x := range l {
					is.Labels = append(is.Labels, str(x))
				}
			}
		}
	}
	is.UpdatedAt = s.tick()
}

func str(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}

var uuid = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

type gqlError struct {
	Message    string         `json:"message"`
	Extensions map[string]any `json:"extensions"`
}

func write(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func failure(w http.ResponseWriter, status int, typ, msg string) {
	write(w, status, map[string]any{"errors": []gqlError{{Message: msg, Extensions: map[string]any{"type": typ, "userPresentableMessage": msg}}}})
}

// ServeHTTP answers POST /graphql as Linear does.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Requests++
	if s.throttle > 0 {
		s.throttle--
		w.Header().Set("Retry-After", "60")
		failure(w, http.StatusTooManyRequests, "ratelimited", "Rate limit exceeded")
		return
	}
	if r.Header.Get("Authorization") != Key {
		failure(w, http.StatusBadRequest, "authentication error", "Authentication required, not authenticated")
		return
	}
	raw, _ := io.ReadAll(r.Body)
	var req struct {
		OperationName string         `json:"operationName"`
		Query         string         `json:"query"`
		Variables     map[string]any `json:"variables"`
	}
	if err := json.Unmarshal(raw, &req); err != nil || req.Query == "" {
		failure(w, http.StatusBadRequest, "invalid input", "Syntax Error: Unexpected <EOF>.")
		return
	}
	data, err := s.run(req.OperationName, req.Variables)
	if err != nil {
		failure(w, http.StatusOK, err[0], err[1])
		return
	}
	write(w, http.StatusOK, map[string]any{"data": data})
}

func (s *Server) team(id string) (*team, []string) {
	if !uuid.MatchString(id) {
		return nil, []string{"invalid input", "Argument Validation Error: id must be a UUID"}
	}
	t := s.teams[id]
	if t == nil {
		return nil, []string{"invalid input", "Entity not found: Team"}
	}
	return t, nil
}

func (s *Server) issue(id string) (*issue, []string) {
	if !uuid.MatchString(id) {
		return nil, []string{"invalid input", "Argument Validation Error: id must be a UUID"}
	}
	is := s.issues[id]
	if is == nil {
		return nil, []string{"invalid input", "Entity not found: Issue"}
	}
	return is, nil
}

func (s *Server) view(is *issue) map[string]any {
	out := map[string]any{"id": is.ID, "identifier": is.Identifier, "title": is.Title, "description": nilIf(is.Description), "dueDate": nilIf(is.DueDate),
		"sortOrder": is.SortOrder, "createdAt": is.CreatedAt, "updatedAt": is.UpdatedAt, "archivedAt": nilIf(is.ArchivedAt),
		"url": "https://linear.app/example/issue/" + is.Identifier, "state": map[string]any{"id": is.State}, "team": map[string]any{"id": is.Team}}
	if is.Assignee != "" {
		out["assignee"] = map[string]any{"id": is.Assignee}
	} else {
		out["assignee"] = nil
	}
	nodes := []map[string]any{}
	for _, g := range is.Labels {
		nodes = append(nodes, map[string]any{"id": g})
	}
	out["labels"] = map[string]any{"nodes": nodes}
	return out
}

func nilIf(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func page(nodes []map[string]any, first int, after string) map[string]any {
	from := 0
	if after != "" {
		from, _ = strconv.Atoi(strings.TrimPrefix(after, "c"))
	}
	from = min(from, len(nodes))
	to := min(from+first, len(nodes))
	return map[string]any{"nodes": nodes[from:to], "pageInfo": map[string]any{"hasNextPage": to < len(nodes), "endCursor": "c" + strconv.Itoa(to)}}
}

func num(v any, def int) int {
	if f, ok := v.(float64); ok {
		return int(f)
	}
	return def
}

func (s *Server) run(op string, v map[string]any) (any, []string) {
	switch op {
	case "Viewer":
		return map[string]any{"viewer": map[string]any{"id": s.me, "name": s.users[s.me]}}, nil
	case "Teams":
		nodes := []map[string]any{}
		for _, g := range s.order {
			t := s.teams[g]
			nodes = append(nodes, map[string]any{"id": t.ID, "name": t.Name, "key": t.Key})
		}
		return map[string]any{"teams": page(nodes, num(v["first"], 50), str(v["after"]))}, nil
	case "Team":
		t, err := s.team(str(v["id"]))
		if err != nil {
			return nil, err
		}
		states, labels, members := []map[string]any{}, []map[string]any{}, []map[string]any{}
		for _, st := range t.States {
			states = append(states, map[string]any{"id": st.ID, "name": st.Name, "position": st.Position, "type": st.Type})
		}
		for _, g := range t.Labels {
			labels = append(labels, map[string]any{"id": g, "name": s.labels[g][0], "color": s.labels[g][1]})
		}
		for _, g := range t.Members {
			members = append(members, map[string]any{"id": g, "name": s.users[g], "displayName": strings.ToLower(strings.Fields(s.users[g])[0]), "email": strings.ToLower(strings.Fields(s.users[g])[0]) + "@example.test"})
		}
		return map[string]any{"team": map[string]any{"id": t.ID, "name": t.Name, "key": t.Key, "states": map[string]any{"nodes": states},
			"labels": map[string]any{"nodes": labels}, "members": map[string]any{"nodes": members}}}, nil
	case "Issues", "Changed":
		t, err := s.team(str(v["team"]))
		if err != nil {
			return nil, err
		}
		since, withArchived := str(v["since"]), v["archived"] == true || op == "Changed"
		var all []*issue
		for _, g := range s.issueIDs {
			if is := s.issues[g]; is.Team == t.ID && (withArchived || is.ArchivedAt == "") && (since == "" || is.UpdatedAt > since) {
				all = append(all, is)
			}
		}
		if op == "Changed" { // newest first, as orderBy: updatedAt gives
			slices.SortStableFunc(all, func(a, b *issue) int { return -strings.Compare(a.UpdatedAt, b.UpdatedAt) })
		}
		nodes := []map[string]any{}
		for _, is := range all {
			nodes = append(nodes, s.view(is))
		}
		return map[string]any{"issues": page(nodes, num(v["first"], 50), str(v["after"]))}, nil
	case "Issue":
		is, err := s.issue(str(v["id"]))
		if err != nil {
			return nil, err
		}
		return map[string]any{"issue": s.view(is)}, nil
	case "IssueCreate":
		in, _ := v["input"].(map[string]any)
		t, err := s.team(str(in["teamId"]))
		if err != nil {
			return nil, err
		}
		if id := str(in["id"]); id != "" {
			if !uuid.MatchString(id) {
				return nil, []string{"invalid input", "Argument Validation Error: id must be a UUID"}
			}
			if s.issues[id] != nil {
				return nil, []string{"invalid input", "Entity already exists: Issue"}
			}
		}
		if str(in["title"]) == "" {
			return nil, []string{"invalid input", "Argument Validation Error: title must be a non-empty string"}
		}
		is := s.newIssue(t, str(in["id"]), str(in["title"]), str(in["stateId"]))
		rest := map[string]any{}
		for k, x := range in {
			if k != "id" && k != "teamId" && k != "title" && k != "stateId" {
				rest[k] = x
			}
		}
		if len(rest) > 0 {
			s.apply(is, rest)
		}
		return map[string]any{"issueCreate": map[string]any{"success": true, "issue": s.view(is)}}, nil
	case "IssueUpdate":
		is, err := s.issue(str(v["id"]))
		if err != nil {
			return nil, err
		}
		in, _ := v["input"].(map[string]any)
		s.apply(is, in)
		return map[string]any{"issueUpdate": map[string]any{"success": true, "issue": s.view(is)}}, nil
	case "IssueArchive":
		is, err := s.issue(str(v["id"]))
		if err != nil {
			return nil, err
		}
		is.ArchivedAt = s.tick()
		is.UpdatedAt = is.ArchivedAt
		return map[string]any{"issueArchive": map[string]any{"success": true, "entity": s.view(is)}}, nil
	case "Comments":
		is, err := s.issue(str(v["id"]))
		if err != nil {
			return nil, err
		}
		nodes := []map[string]any{}
		for _, c := range s.comments {
			if c.Issue == is.ID {
				nodes = append(nodes, commentView(c))
			}
		}
		return map[string]any{"issue": map[string]any{"id": is.ID, "comments": page(nodes, num(v["first"], 50), str(v["after"]))}}, nil
	case "CommentCreate":
		in, _ := v["input"].(map[string]any)
		is, err := s.issue(str(in["issueId"]))
		if err != nil {
			return nil, err
		}
		id := str(in["id"])
		if id == "" {
			id = s.id()
		}
		for _, c := range s.comments {
			if c.ID == id {
				return nil, []string{"invalid input", "Entity already exists: Comment"}
			}
		}
		c := &comment{ID: id, Issue: is.ID, Body: str(in["body"]), User: s.me, CreatedAt: s.tick()}
		s.comments = append(s.comments, c)
		is.UpdatedAt = c.CreatedAt
		return map[string]any{"commentCreate": map[string]any{"success": true, "comment": commentView(c)}}, nil
	case "NewComments":
		t, err := s.team(str(v["team"]))
		if err != nil {
			return nil, err
		}
		since := str(v["since"])
		nodes := []map[string]any{}
		for _, c := range s.comments {
			if is := s.issues[c.Issue]; is.Team == t.ID && c.CreatedAt > since {
				nodes = append(nodes, commentView(c))
			}
		}
		return map[string]any{"comments": page(nodes, num(v["first"], 50), str(v["after"]))}, nil
	}
	return nil, []string{"invalid input", "Cannot query field for operation " + op}
}

func commentView(c *comment) map[string]any {
	return map[string]any{"id": c.ID, "body": c.Body, "createdAt": c.CreatedAt, "user": map[string]any{"id": c.User}, "issue": map[string]any{"id": c.Issue}}
}
