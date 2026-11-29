// Package jirasim is a small Jira Cloud REST API (version 2) in memory,
// written from Atlassian's reference (forge 30o): the endpoints the
// tasks.jira type calls, with Jira's error bodies (`errorMessages`,
// `errors`), its timestamps (`2026-11-27T10:00:05.000+0000`, not RFC 3339),
// workflow transitions, token-paged JQL search and a JQL subset: `AND` of
// `project = K`, `statusCategory != Done`, `labels = "x"` and
// `updated >= "yyyy-MM-dd HH:mm"`, then `ORDER BY Rank|updated|created`.
// The cassette in ../testdata is written from it (until a real site
// records one, deferred to Dec 15).
//
// Ids are numbers made in order, and the clock starts at
// 2026-11-27T10:00:00Z and moves one second per change, so a run against a
// fresh server writes the same cassette every time.
package jirasim

import (
	"encoding/base64"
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

// The credentials the simulator accepts.
const (
	Email = "ada@example.test"
	Token = "good-token"
)

// Project is a seeded project.
type Project struct {
	Key      string
	Name     string
	Statuses []string // workflow statuses in order; the first is the initial one, the last is Done
	Members  []string // names beside the credentials' user
	Issues   int      // spread over the statuses, named "Issue <n>"
}

type status struct {
	ID, Name, Category string
}

type issue struct {
	ID, Key, Project string
	Summary, Desc    string
	Status           string
	Assignee, Due    string
	Labels           []string
	Created, Updated string
	Comments         []comment
	n                int
}

type comment struct {
	ID, Body, Author, Created string
}

type project struct {
	ID, Key, Name string
	Statuses      []status
	Members       []string
	n             int
}

// Server is the simulated API.
type Server struct {
	mu       sync.Mutex
	n        int
	clock    time.Time
	users    map[string]string // account id → name
	me       string
	projects map[string]*project // by key
	order    []string
	issues   map[string]*issue // by id
	ids      []string
	throttle int
	// Requests counts the requests served, for tests.
	Requests int
}

// New makes an empty server whose credentials belong to Ada Lovelace.
func New() *Server {
	s := &Server{clock: Start, users: map[string]string{}, projects: map[string]*project{}, issues: map[string]*issue{}}
	s.me = s.id()
	s.users[s.me] = "Ada Lovelace"
	return s
}

func (s *Server) id() string {
	s.n++
	return strconv.Itoa(10000 + s.n)
}

func (s *Server) tick() string {
	s.clock = s.clock.Add(time.Second)
	return s.clock.Format("2006-01-02T15:04:05.000-0700")
}

// Seed makes a project; it gives its key and its statuses' ids.
func (s *Server) Seed(p Project) (string, []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	pr := &project{ID: s.id(), Key: p.Key, Name: p.Name, Members: []string{s.me}}
	s.projects[pr.Key] = pr
	s.order = append(s.order, pr.Key)
	var ids []string
	for i, name := range p.Statuses {
		cat := "indeterminate"
		switch {
		case i == 0:
			cat = "new"
		case i == len(p.Statuses)-1:
			cat = "done"
		}
		st := status{ID: s.id(), Name: name, Category: cat}
		pr.Statuses = append(pr.Statuses, st)
		ids = append(ids, st.ID)
	}
	for _, name := range p.Members {
		g := "acc-" + s.id()
		s.users[g] = name
		pr.Members = append(pr.Members, g)
	}
	for i := 1; i <= p.Issues && len(ids) > 0; i++ {
		is := s.newIssue(pr, fmt.Sprintf("Issue %d", i))
		is.Status = ids[(i-1)%len(ids)]
	}
	return pr.Key, ids
}

func (s *Server) newIssue(pr *project, summary string) *issue {
	pr.n++
	at := s.tick()
	is := &issue{ID: s.id(), Key: fmt.Sprintf("%s-%d", pr.Key, pr.n), Project: pr.Key, Summary: summary, Status: pr.Statuses[0].ID, Created: at, Updated: at}
	s.issues[is.ID] = is
	s.ids = append(s.ids, is.ID)
	return is
}

// Issue is an issue as Issues gives it, for tests.
type Issue struct{ ID, Key, Summary, Desc, Status, Updated string }

// Issues gives a project's issues whose status is not Done, in the order
// made.
func (s *Server) Issues(key string) []Issue {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Issue
	for _, g := range s.ids {
		if is := s.issues[g]; is.Project == key && s.category(is) != "done" {
			out = append(out, Issue{ID: is.ID, Key: is.Key, Summary: is.Summary, Desc: is.Desc, Status: is.Status, Updated: is.Updated})
		}
	}
	return out
}

// Change changes an issue as someone in Jira would (summary, description,
// status); it gives its new updated stamp.
func (s *Server) Change(id string, set map[string]any) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	is := s.issues[id]
	if is == nil {
		return ""
	}
	for k, v := range set {
		switch k {
		case "summary":
			is.Summary = str(v)
		case "description":
			is.Desc = str(v)
		case "status":
			is.Status = str(v)
		}
	}
	is.Updated = s.tick()
	return is.Updated
}

// Throttle answers the next n requests with 429.
func (s *Server) Throttle(n int) {
	s.mu.Lock()
	s.throttle = n
	s.mu.Unlock()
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

func (s *Server) category(is *issue) string {
	for _, st := range s.projects[is.Project].Statuses {
		if st.ID == is.Status {
			return st.Category
		}
	}
	return ""
}

func write(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json;charset=UTF-8")
	w.WriteHeader(status)
	if body != nil {
		_ = json.NewEncoder(w).Encode(body)
	}
}

func fail(w http.ResponseWriter, status int, msg string) {
	write(w, status, map[string]any{"errorMessages": []string{msg}, "errors": map[string]any{}})
}

// ServeHTTP answers /rest/api/2/... as Jira does.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Requests++
	if s.throttle > 0 {
		s.throttle--
		w.Header().Set("Retry-After", "30")
		fail(w, http.StatusTooManyRequests, "Rate limit exceeded")
		return
	}
	if r.Header.Get("Authorization") != "Basic "+base64.StdEncoding.EncodeToString([]byte(Email+":"+Token)) {
		w.Header().Set("WWW-Authenticate", "Basic realm=\"Jira\"")
		fail(w, http.StatusUnauthorized, "Client must be authenticated to access this resource.")
		return
	}
	in := map[string]any{}
	if raw, _ := io.ReadAll(r.Body); len(raw) > 0 {
		if err := json.Unmarshal(raw, &in); err != nil {
			fail(w, http.StatusBadRequest, "Unrecognized token: invalid JSON")
			return
		}
	}
	p := strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path, "/rest/api/2"), "/"), "/")
	q := r.URL.Query()
	get, post, put := r.Method == http.MethodGet, r.Method == http.MethodPost, r.Method == http.MethodPut
	switch {
	case get && len(p) == 1 && p[0] == "myself":
		write(w, 200, map[string]any{"accountId": s.me, "displayName": s.users[s.me], "emailAddress": Email})
	case get && len(p) == 2 && p[0] == "project" && p[1] == "search":
		vals := []map[string]any{}
		for _, k := range s.order {
			vals = append(vals, s.projectView(s.projects[k]))
		}
		write(w, 200, map[string]any{"values": vals, "isLast": true, "startAt": 0, "maxResults": 50, "total": len(vals)})
	case get && len(p) >= 2 && p[0] == "project":
		pr := s.projects[p[1]]
		if pr == nil {
			fail(w, 404, "No project could be found with key '"+p[1]+"'.")
			return
		}
		switch {
		case len(p) == 2:
			write(w, 200, s.projectView(pr))
		case len(p) == 3 && p[2] == "statuses":
			ss := []map[string]any{}
			for _, st := range pr.Statuses {
				ss = append(ss, map[string]any{"id": st.ID, "name": st.Name, "statusCategory": map[string]any{"key": st.Category}})
			}
			write(w, 200, []map[string]any{{"id": "1", "name": "Task", "statuses": ss}})
		default:
			fail(w, 404, "not served by the simulator")
		}
	case get && len(p) == 3 && p[0] == "user" && p[1] == "assignable" && p[2] == "search":
		pr := s.projects[q.Get("project")]
		if pr == nil {
			fail(w, 404, "No project could be found with key '"+q.Get("project")+"'.")
			return
		}
		out := []map[string]any{}
		for _, g := range pr.Members {
			out = append(out, map[string]any{"accountId": g, "displayName": s.users[g], "emailAddress": strings.ToLower(strings.Fields(s.users[g])[0]) + "@example.test"})
		}
		write(w, 200, out)
	case get && len(p) == 1 && p[0] == "label":
		set := map[string]bool{}
		for _, is := range s.issues {
			for _, l := range is.Labels {
				set[l] = true
			}
		}
		vals := []string{"Launch"}
		for l := range set {
			if !strings.HasPrefix(l, "axiom-") && !slices.Contains(vals, l) {
				vals = append(vals, l)
			}
		}
		slices.Sort(vals)
		write(w, 200, map[string]any{"values": vals, "isLast": true, "total": len(vals)})
	case get && len(p) == 2 && p[0] == "search" && p[1] == "jql":
		s.search(w, q)
	case post && len(p) == 1 && p[0] == "issue":
		s.create(w, in)
	case len(p) >= 2 && p[0] == "issue":
		is := s.issues[p[1]]
		for _, x := range s.issues {
			if x.Key == p[1] {
				is = x
			}
		}
		if is == nil {
			fail(w, 404, "Issue does not exist or you do not have permission to see it.")
			return
		}
		s.issueRoute(w, r.Method, is, p[2:], in, q)
	default:
		_ = put
		fail(w, 404, "not served by the simulator")
	}
}

func (s *Server) projectView(pr *project) map[string]any {
	return map[string]any{"id": pr.ID, "key": pr.Key, "name": pr.Name, "archived": false, "self": "https://jira.example.test/rest/api/2/project/" + pr.ID}
}

func (s *Server) view(is *issue) map[string]any {
	st := status{}
	for _, x := range s.projects[is.Project].Statuses {
		if x.ID == is.Status {
			st = x
		}
	}
	fields := map[string]any{"summary": is.Summary, "description": nilIf(is.Desc), "status": map[string]any{"id": st.ID, "name": st.Name, "statusCategory": map[string]any{"key": st.Category}},
		"duedate": nilIf(is.Due), "labels": nonNil(is.Labels), "created": is.Created, "updated": is.Updated, "project": map[string]any{"key": is.Project}}
	if is.Assignee != "" {
		fields["assignee"] = map[string]any{"accountId": is.Assignee, "displayName": s.users[is.Assignee]}
	} else {
		fields["assignee"] = nil
	}
	cs := []map[string]any{}
	for _, c := range is.Comments {
		cs = append(cs, commentView(c))
	}
	fields["comment"] = map[string]any{"comments": cs, "total": len(cs), "startAt": 0, "maxResults": 1000}
	return map[string]any{"id": is.ID, "key": is.Key, "self": "https://jira.example.test/rest/api/2/issue/" + is.ID, "fields": fields}
}

func commentView(c comment) map[string]any {
	return map[string]any{"id": c.ID, "body": c.Body, "created": c.Created, "author": map[string]any{"accountId": c.Author}}
}

func nilIf(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

var (
	clauseProject = regexp.MustCompile(`^project\s*=\s*"?([A-Za-z0-9_]+)"?$`)
	clauseLabel   = regexp.MustCompile(`^labels\s*=\s*"([^"]*)"$`)
	clauseUpdated = regexp.MustCompile(`^updated\s*>=\s*"([^"]*)"$`)
	orderBy       = regexp.MustCompile(`(?i)\s+ORDER BY\s+(\w+)\s*(ASC|DESC)?\s*$`)
)

// search is GET /search/jql: the JQL subset above, nextPageToken paging.
func (s *Server) search(w http.ResponseWriter, q map[string][]string) {
	jql := first(q["jql"])
	order, dir := "Rank", "ASC"
	if m := orderBy.FindStringSubmatch(jql); m != nil {
		order = m[1]
		if m[2] != "" {
			dir = strings.ToUpper(m[2])
		}
		jql = orderBy.ReplaceAllString(jql, "")
	}
	var match []func(*issue) bool
	for _, c := range regexp.MustCompile(`(?i)\s+AND\s+`).Split(strings.TrimSpace(jql), -1) {
		c = strings.TrimSpace(c)
		switch {
		case c == "":
		case clauseProject.MatchString(c):
			k := clauseProject.FindStringSubmatch(c)[1]
			if s.projects[k] == nil {
				fail(w, 400, "Error in the JQL Query: The value '"+k+"' does not exist for the field 'project'.")
				return
			}
			match = append(match, func(is *issue) bool { return is.Project == k })
		case strings.EqualFold(c, "statusCategory != Done"):
			match = append(match, func(is *issue) bool { return s.category(is) != "done" })
		case clauseLabel.MatchString(c):
			l := clauseLabel.FindStringSubmatch(c)[1]
			match = append(match, func(is *issue) bool { return slices.Contains(is.Labels, l) })
		case clauseUpdated.MatchString(c):
			t, err := time.Parse("2006-01-02 15:04", clauseUpdated.FindStringSubmatch(c)[1])
			if err != nil {
				fail(w, 400, "Error in the JQL Query: The date value is not valid.")
				return
			}
			match = append(match, func(is *issue) bool { return stamp(is.Updated).Truncate(time.Minute).Compare(t) >= 0 })
		default:
			fail(w, 400, "Error in the JQL Query: unsupported clause '"+c+"'.")
			return
		}
	}
	var all []*issue
	for _, g := range s.ids {
		is := s.issues[g]
		ok := true
		for _, m := range match {
			ok = ok && m(is)
		}
		if ok {
			all = append(all, is)
		}
	}
	switch strings.ToLower(order) {
	case "updated":
		slices.SortStableFunc(all, func(a, b *issue) int { return strings.Compare(a.Updated, b.Updated) })
	case "created":
		slices.SortStableFunc(all, func(a, b *issue) int { return strings.Compare(a.Created, b.Created) })
	} // Rank: the order made, with Done statuses where they are
	if dir == "DESC" {
		slices.Reverse(all)
	}
	limit, _ := strconv.Atoi(first(q["maxResults"]))
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	from := 0
	if tok := first(q["nextPageToken"]); tok != "" {
		from, _ = strconv.Atoi(strings.TrimPrefix(tok, "t"))
	}
	from = min(from, len(all))
	to := min(from+limit, len(all))
	out := []map[string]any{}
	for _, is := range all[from:to] {
		out = append(out, s.view(is))
	}
	res := map[string]any{"issues": out, "isLast": to >= len(all)}
	if to < len(all) {
		res["nextPageToken"] = "t" + strconv.Itoa(to)
	}
	write(w, 200, res)
}

// stamp parses Jira's timestamp.
func stamp(v string) time.Time {
	t, _ := time.Parse("2006-01-02T15:04:05.000-0700", v)
	return t
}

func first(v []string) string {
	if len(v) == 0 {
		return ""
	}
	return v[0]
}

func (s *Server) create(w http.ResponseWriter, in map[string]any) {
	f, _ := in["fields"].(map[string]any)
	proj, _ := f["project"].(map[string]any)
	pr := s.projects[str(proj["key"])]
	if pr == nil {
		write(w, 400, map[string]any{"errorMessages": []string{}, "errors": map[string]any{"project": "valid project is required"}})
		return
	}
	if str(f["summary"]) == "" {
		write(w, 400, map[string]any{"errorMessages": []string{}, "errors": map[string]any{"summary": "You must specify a summary of the issue."}})
		return
	}
	is := s.newIssue(pr, str(f["summary"]))
	s.setFields(is, f)
	write(w, 201, map[string]any{"id": is.ID, "key": is.Key, "self": "https://jira.example.test/rest/api/2/issue/" + is.ID})
}

func (s *Server) setFields(is *issue, f map[string]any) {
	for k, v := range f {
		switch k {
		case "summary":
			is.Summary = str(v)
		case "description":
			is.Desc = str(v)
		case "duedate":
			is.Due = str(v)
		case "assignee":
			is.Assignee = ""
			if m, ok := v.(map[string]any); ok {
				is.Assignee = str(m["accountId"])
			}
		case "labels":
			is.Labels = nil
			if l, ok := v.([]any); ok {
				for _, x := range l {
					is.Labels = append(is.Labels, str(x))
				}
			}
		}
	}
	is.Updated = s.tick()
}

func (s *Server) transitions(is *issue) []map[string]any {
	out := []map[string]any{}
	for _, st := range s.projects[is.Project].Statuses {
		if st.ID != is.Status {
			out = append(out, map[string]any{"id": "t" + st.ID, "name": "Move to " + st.Name, "to": map[string]any{"id": st.ID, "name": st.Name, "statusCategory": map[string]any{"key": st.Category}}})
		}
	}
	return out
}

func (s *Server) issueRoute(w http.ResponseWriter, method string, is *issue, p []string, in map[string]any, q map[string][]string) {
	switch {
	case method == http.MethodGet && len(p) == 0:
		write(w, 200, s.view(is))
	case method == http.MethodPut && len(p) == 0:
		f, _ := in["fields"].(map[string]any)
		s.setFields(is, f)
		write(w, http.StatusNoContent, nil)
	case len(p) == 1 && p[0] == "transitions" && method == http.MethodGet:
		write(w, 200, map[string]any{"transitions": s.transitions(is)})
	case len(p) == 1 && p[0] == "transitions" && method == http.MethodPost:
		tr, _ := in["transition"].(map[string]any)
		for _, t := range s.transitions(is) {
			if t["id"] == str(tr["id"]) {
				is.Status = strings.TrimPrefix(str(tr["id"]), "t")
				is.Updated = s.tick()
				write(w, http.StatusNoContent, nil)
				return
			}
		}
		fail(w, 400, "Transition id '"+str(tr["id"])+"' is not valid for this issue.")
	case len(p) == 1 && p[0] == "comment" && method == http.MethodGet:
		cs := []map[string]any{}
		for _, c := range is.Comments {
			cs = append(cs, commentView(c))
		}
		write(w, 200, map[string]any{"comments": cs, "total": len(cs), "startAt": 0, "maxResults": 1000})
	case len(p) == 1 && p[0] == "comment" && method == http.MethodPost:
		if str(in["body"]) == "" {
			write(w, 400, map[string]any{"errorMessages": []string{}, "errors": map[string]any{"comment": "Comment body can not be empty!"}})
			return
		}
		c := comment{ID: s.id(), Body: str(in["body"]), Author: s.me, Created: s.tick()}
		is.Comments = append(is.Comments, c)
		is.Updated = c.Created
		write(w, 201, commentView(c))
	default:
		fail(w, 404, "not served by the simulator")
	}
}
