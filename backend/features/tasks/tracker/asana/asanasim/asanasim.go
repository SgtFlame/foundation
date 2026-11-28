// Package asanasim is a small Asana REST API (1.0) in memory, written from
// Asana's API reference (forge 30j): the endpoints the tasks.asana type
// calls, with Asana's `{data}` and `{errors}` envelopes, offset paging,
// `modified_at`, section moves and the project event stream with its
// sync tokens (a first call without a token, or one that expired, gets a
// 412 with a new token). The cassette in ../testdata is written from it
// (until a real project records one, deferred to Dec 15).
//
// Ids are numbers made in order, and the clock starts at
// 2026-11-27T10:00:00Z and moves one second per change, so a run against a
// fresh server writes the same cassette every time.
package asanasim

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Start is the simulated clock's first time.
var Start = time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)

// Me is the token's user.
const (
	MeName  = "Ada Lovelace"
	MeEmail = "ada@example.test"
)

// Project is a seeded project.
type Project struct {
	Name     string
	Sections []string
	Members  []string // names beside the token's user
	Tags     []string
	Tasks    int // spread over the sections, named "Task <n>"
}

type user struct {
	GID   string `json:"gid"`
	Name  string `json:"name"`
	Email string `json:"email,omitempty"`
}

type task struct {
	GID        string
	Name       string
	Notes      string
	Assignee   string
	DueOn      string
	StartOn    string
	Tags       []string
	Completed  bool
	ModifiedAt string
	External   string
	Parent     string
	Project    string
	Section    string
	Stories    []story
}

type story struct {
	GID       string
	Text      string
	CreatedBy string
	CreatedAt string
}

type project struct {
	GID      string
	Name     string
	Archived bool
	Sections []string // section gids, in order
	Members  []string // user gids
	Tasks    []string // task gids in the project's order
}

type event struct {
	Action, Type, Resource, Parent, At string
}

// Server is the simulated API.
type Server struct {
	mu       sync.Mutex
	n        int
	clock    time.Time
	me       user
	ws       string
	users    map[string]user
	projects map[string]*project
	order    []string
	sections map[string]string // section gid → name
	tags     map[string]string // tag gid → name
	tasks    map[string]*task
	events   map[string][]event // project gid → events
	syncs    map[string]int     // sync token → events seen
	tokens   int                // sync tokens made
	throttle int
	// Requests counts the requests served, for tests.
	Requests int
}

// New makes an empty server whose token belongs to Ada Lovelace.
func New() *Server {
	s := &Server{clock: Start, users: map[string]user{}, projects: map[string]*project{}, sections: map[string]string{}, tags: map[string]string{},
		tasks: map[string]*task{}, events: map[string][]event{}, syncs: map[string]int{}}
	s.ws = s.id()
	s.me = user{GID: s.id(), Name: MeName, Email: MeEmail}
	s.users[s.me.GID] = s.me
	return s
}

func (s *Server) id() string {
	s.n++
	return strconv.Itoa(1200000000000000 + s.n)
}

func (s *Server) tick() string {
	s.clock = s.clock.Add(time.Second)
	return s.clock.Format("2006-01-02T15:04:05.000Z")
}

// Seed makes a project; it gives its gid and its sections' gids.
func (s *Server) Seed(p Project) (string, []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	pr := &project{GID: s.id(), Name: p.Name, Members: []string{s.me.GID}}
	s.projects[pr.GID] = pr
	s.order = append(s.order, pr.GID)
	for _, name := range p.Sections {
		g := s.id()
		s.sections[g] = name
		pr.Sections = append(pr.Sections, g)
	}
	for _, name := range p.Members {
		u := user{GID: s.id(), Name: name, Email: strings.ToLower(strings.Fields(name)[0]) + "@example.test"}
		s.users[u.GID] = u
		pr.Members = append(pr.Members, u.GID)
	}
	for _, name := range p.Tags {
		s.tags[s.id()] = name
	}
	for i := 1; i <= p.Tasks && len(pr.Sections) > 0; i++ {
		t := s.newTask(pr, pr.Sections[(i-1)%len(pr.Sections)], fmt.Sprintf("Task %d", i))
		_ = t
	}
	return pr.GID, slices.Clone(pr.Sections)
}

// Tasks gives a project's incomplete tasks (not subtasks), in its order.
func (s *Server) Tasks(projectGID string) []Task {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Task
	for _, g := range s.projects[projectGID].Tasks {
		if t := s.tasks[g]; !t.Completed && t.Parent == "" {
			out = append(out, Task{GID: t.GID, Name: t.Name, Notes: t.Notes, Section: t.Section, ModifiedAt: t.ModifiedAt, Completed: t.Completed})
		}
	}
	return out
}

// Task is a task as Tasks gives it, for tests.
type Task struct {
	GID, Name, Notes, Section, ModifiedAt string
	Completed                             bool
}

// Change changes a task as someone in Asana would (name, notes, section,
// completed), recording its event; it gives its new modified_at.
func (s *Server) Change(gid string, set map[string]any) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.tasks[gid]
	if t == nil {
		return ""
	}
	s.apply(t, set)
	if sec, ok := set["section"].(string); ok && sec != t.Section {
		s.moveTo(t, sec, "", "")
	}
	return t.ModifiedAt
}

// Throttle answers the next n requests with 429.
func (s *Server) Throttle(n int) {
	s.mu.Lock()
	s.throttle = n
	s.mu.Unlock()
}

// Expire makes every sync token expire, as Asana does after a while.
func (s *Server) Expire() {
	s.mu.Lock()
	s.syncs = map[string]int{}
	s.mu.Unlock()
}

func (s *Server) newTask(pr *project, section, name string) *task {
	t := &task{GID: s.id(), Name: name, Project: pr.GID, Section: section, ModifiedAt: s.tick()}
	s.tasks[t.GID] = t
	pr.Tasks = append(pr.Tasks, t.GID)
	s.emit(pr.GID, "added", "task", t.GID, "")
	return t
}

func (s *Server) emit(project, action, typ, gid, parent string) {
	s.events[project] = append(s.events[project], event{Action: action, Type: typ, Resource: gid, Parent: parent, At: s.tick()})
}

func (s *Server) touch(t *task) {
	t.ModifiedAt = s.tick()
}

// apply sets the plain fields of a task and records one change event.
func (s *Server) apply(t *task, set map[string]any) {
	for k, v := range set {
		switch k {
		case "name":
			t.Name = str(v)
		case "notes":
			t.Notes = str(v)
		case "assignee":
			t.Assignee = str(v)
		case "due_on":
			t.DueOn = str(v)
		case "start_on":
			t.StartOn = str(v)
		case "completed":
			t.Completed, _ = v.(bool)
		}
	}
	s.touch(t)
	if t.Project != "" {
		s.emit(t.Project, "changed", "task", t.GID, "")
	}
}

// moveTo puts a task in a section before or after another task of it.
func (s *Server) moveTo(t *task, section, before, after string) {
	pr := s.projects[t.Project]
	pr.Tasks = slices.DeleteFunc(pr.Tasks, func(g string) bool { return g == t.GID })
	t.Section = section
	at := len(pr.Tasks)
	// the end of its section by default
	last := -1
	for i, g := range pr.Tasks {
		if s.tasks[g].Section == section {
			last = i
		}
	}
	if last >= 0 {
		at = last + 1
	} else if i := slices.Index(pr.Sections, section); i >= 0 {
		at = 0
		for j, g := range pr.Tasks {
			if slices.Index(pr.Sections, s.tasks[g].Section) < i {
				at = j + 1
			}
		}
	}
	if i := slices.Index(pr.Tasks, before); before != "" && i >= 0 {
		at = i
	}
	if i := slices.Index(pr.Tasks, after); after != "" && i >= 0 {
		at = i + 1
	}
	pr.Tasks = slices.Insert(pr.Tasks, at, t.GID)
	s.touch(t)
	s.emit(pr.GID, "changed", "task", t.GID, "")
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

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=UTF-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, status int, msg string) {
	reply(w, status, map[string]any{"errors": []map[string]any{{"message": msg, "help": "For more information on API status codes and how to handle them, read the docs on errors: https://developers.asana.com/docs/errors"}}})
}

// ServeHTTP answers /api/1.0/... as Asana does.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Requests++
	if s.throttle > 0 {
		s.throttle--
		w.Header().Set("Retry-After", "30")
		fail(w, http.StatusTooManyRequests, "You have exceeded the rate limit")
		return
	}
	if r.Header.Get("Authorization") != "Bearer good-token" {
		fail(w, http.StatusUnauthorized, "Not Authorized")
		return
	}
	in := map[string]any{}
	if r.Body != nil {
		raw, _ := io.ReadAll(r.Body)
		if len(raw) > 0 {
			var body struct{ Data map[string]any }
			if err := json.Unmarshal(raw, &body); err != nil {
				fail(w, http.StatusBadRequest, "Could not parse request data, invalid JSON")
				return
			}
			in = body.Data
		}
	}
	p := strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/1.0"), "/"), "/")
	q := r.URL.Query()
	get, post, put, del := r.Method == http.MethodGet, r.Method == http.MethodPost, r.Method == http.MethodPut, r.Method == http.MethodDelete
	switch {
	case get && len(p) == 2 && p[0] == "users" && p[1] == "me":
		reply(w, 200, map[string]any{"data": map[string]any{"gid": s.me.GID, "name": s.me.Name, "email": s.me.Email, "workspaces": []map[string]any{{"gid": s.ws, "name": "Workspace"}}}})
	case get && len(p) == 1 && p[0] == "projects":
		out := []map[string]any{}
		for _, g := range s.order {
			if pr := s.projects[g]; q.Get("archived") == "" || q.Get("archived") == strconv.FormatBool(pr.Archived) {
				out = append(out, s.projectView(pr, false))
			}
		}
		reply(w, 200, map[string]any{"data": out})
	case get && len(p) >= 2 && p[0] == "projects":
		pr := s.project(w, p[1])
		if pr == nil {
			return
		}
		switch {
		case len(p) == 2:
			reply(w, 200, map[string]any{"data": s.projectView(pr, true)})
		case len(p) == 3 && p[2] == "sections":
			out := []map[string]any{}
			for _, g := range pr.Sections {
				out = append(out, map[string]any{"gid": g, "name": s.sections[g], "resource_type": "section"})
			}
			reply(w, 200, map[string]any{"data": out})
		default:
			fail(w, 404, "not served by the simulator")
		}
	case get && len(p) == 3 && p[0] == "workspaces" && p[2] == "tags":
		out := []map[string]any{}
		gids := make([]string, 0, len(s.tags))
		for g := range s.tags {
			gids = append(gids, g)
		}
		slices.Sort(gids)
		for _, g := range gids {
			out = append(out, map[string]any{"gid": g, "name": s.tags[g], "color": "light-green", "resource_type": "tag"})
		}
		reply(w, 200, map[string]any{"data": out})
	case get && len(p) == 1 && p[0] == "tasks":
		s.listTasks(w, q)
	case post && len(p) == 1 && p[0] == "tasks":
		s.createTask(w, in)
	case len(p) >= 2 && p[0] == "tasks":
		t := s.task(w, p[1])
		if t == nil {
			return
		}
		s.taskRoute(w, r.Method, t, p[2:], in, q)
	case post && len(p) == 3 && p[0] == "sections" && p[2] == "addTask":
		if _, ok := s.sections[p[1]]; !ok {
			fail(w, 404, "section: Unknown object: "+p[1])
			return
		}
		t := s.task(w, str(in["task"]))
		if t == nil {
			return
		}
		s.moveTo(t, p[1], str(in["insert_before"]), str(in["insert_after"]))
		reply(w, 200, map[string]any{"data": map[string]any{}})
	case get && len(p) == 2 && p[0] == "stories":
		for _, t := range s.tasks {
			for _, st := range t.Stories {
				if st.GID == p[1] {
					reply(w, 200, map[string]any{"data": map[string]any{"gid": st.GID, "text": st.Text, "type": "comment", "resource_subtype": "comment_added", "created_at": st.CreatedAt, "resource_type": "story"}})
					return
				}
			}
		}
		fail(w, 404, "story: Unknown object: "+p[1])
	case get && len(p) == 1 && p[0] == "events":
		s.eventsRoute(w, q)
	default:
		_ = put
		_ = del
		fail(w, 404, "not served by the simulator")
	}
}

func (s *Server) project(w http.ResponseWriter, gid string) *project {
	if _, err := strconv.Atoi(gid); err != nil {
		fail(w, http.StatusBadRequest, "project: Not a recognized ID: "+gid)
		return nil
	}
	pr := s.projects[gid]
	if pr == nil {
		fail(w, http.StatusNotFound, "project: Unknown object: "+gid)
	}
	return pr
}

func (s *Server) task(w http.ResponseWriter, gid string) *task {
	if _, err := strconv.Atoi(gid); err != nil {
		fail(w, http.StatusBadRequest, "task: Not a recognized ID: "+gid)
		return nil
	}
	t := s.tasks[gid]
	if t == nil {
		fail(w, http.StatusNotFound, "task: Unknown object: "+gid)
	}
	return t
}

func (s *Server) projectView(pr *project, members bool) map[string]any {
	out := map[string]any{"gid": pr.GID, "name": pr.Name, "archived": pr.Archived, "permalink_url": "https://app.asana.test/0/" + pr.GID, "resource_type": "project"}
	if members {
		ms := []map[string]any{}
		for _, g := range pr.Members {
			u := s.users[g]
			ms = append(ms, map[string]any{"gid": u.GID, "name": u.Name, "email": u.Email, "resource_type": "user"})
		}
		out["members"] = ms
	}
	return out
}

func (s *Server) view(t *task) map[string]any {
	out := map[string]any{"gid": t.GID, "name": t.Name, "notes": t.Notes, "completed": t.Completed, "modified_at": t.ModifiedAt,
		"due_on": nilIf(t.DueOn), "start_on": nilIf(t.StartOn), "due_at": nil, "permalink_url": "https://app.asana.test/0/" + t.Project + "/" + t.GID, "resource_type": "task"}
	if t.Assignee != "" {
		out["assignee"] = map[string]any{"gid": t.Assignee, "resource_type": "user"}
	} else {
		out["assignee"] = nil
	}
	out["num_subtasks"] = len(s.subtasks(t))
	tags := []map[string]any{}
	for _, g := range t.Tags {
		tags = append(tags, map[string]any{"gid": g, "name": s.tags[g], "resource_type": "tag"})
	}
	out["tags"] = tags
	if t.External != "" {
		out["external"] = map[string]any{"gid": t.External}
	}
	if t.Project != "" {
		out["memberships"] = []map[string]any{{"project": map[string]any{"gid": t.Project}, "section": map[string]any{"gid": t.Section, "name": s.sections[t.Section]}}}
	} else {
		out["memberships"] = []any{}
	}
	return out
}

func nilIf(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func (s *Server) listTasks(w http.ResponseWriter, q map[string][]string) {
	pr := s.project(w, first(q["project"]))
	if pr == nil {
		return
	}
	var all []*task
	for _, g := range pr.Tasks {
		if t := s.tasks[g]; t.Parent == "" && (!t.Completed || first(q["completed_since"]) != "now") {
			all = append(all, t)
		}
	}
	// a project lists its tasks by section, in the sections' order
	slices.SortStableFunc(all, func(a, b *task) int {
		return slices.Index(pr.Sections, a.Section) - slices.Index(pr.Sections, b.Section)
	})
	limit, _ := strconv.Atoi(first(q["limit"]))
	if limit <= 0 || limit > 100 {
		limit = 100
	}
	from := 0
	if o := first(q["offset"]); o != "" {
		from, _ = strconv.Atoi(strings.TrimPrefix(o, "o"))
	}
	from = min(from, len(all))
	to := min(from+limit, len(all))
	out := []map[string]any{}
	for _, t := range all[from:to] {
		out = append(out, s.view(t))
	}
	res := map[string]any{"data": out, "next_page": nil}
	if to < len(all) {
		res["next_page"] = map[string]any{"offset": "o" + strconv.Itoa(to), "path": "/tasks?offset=o" + strconv.Itoa(to), "uri": "https://app.asana.com/api/1.0/tasks?offset=o" + strconv.Itoa(to)}
	}
	reply(w, 200, res)
}

func first(v []string) string {
	if len(v) == 0 {
		return ""
	}
	return v[0]
}

func (s *Server) createTask(w http.ResponseWriter, in map[string]any) {
	var pr *project
	section := ""
	if ms, ok := in["memberships"].([]any); ok && len(ms) > 0 {
		m, _ := ms[0].(map[string]any)
		pr = s.project(w, str(m["project"]))
		section = str(m["section"])
		if pr == nil {
			return
		}
	} else if ps, ok := in["projects"].([]any); ok && len(ps) > 0 {
		if pr = s.project(w, str(ps[0])); pr == nil {
			return
		}
		section = pr.Sections[0]
	}
	if str(in["name"]) == "" {
		fail(w, http.StatusBadRequest, "name: Missing input")
		return
	}
	t := &task{GID: s.id(), Name: str(in["name"]), Notes: str(in["notes"]), Assignee: str(in["assignee"]), DueOn: str(in["due_on"]), StartOn: str(in["start_on"]), ModifiedAt: s.tick()}
	if ex, ok := in["external"].(map[string]any); ok {
		t.External = str(ex["gid"])
	}
	if parent := str(in["parent"]); parent != "" {
		t.Parent = parent
	}
	s.tasks[t.GID] = t
	if pr != nil {
		t.Project, t.Section = pr.GID, section
		pr.Tasks = append(pr.Tasks, t.GID)
		s.moveTo(t, section, "", "")
		s.emit(pr.GID, "added", "task", t.GID, "")
	}
	reply(w, 201, map[string]any{"data": s.view(t)})
}

func (s *Server) taskRoute(w http.ResponseWriter, method string, t *task, p []string, in map[string]any, q map[string][]string) {
	switch {
	case method == http.MethodGet && len(p) == 0:
		reply(w, 200, map[string]any{"data": s.view(t)})
	case method == http.MethodPut && len(p) == 0:
		set := map[string]any{}
		for _, k := range []string{"name", "notes", "assignee", "due_on", "start_on", "completed"} {
			if v, ok := in[k]; ok {
				set[k] = v
			}
		}
		s.apply(t, set)
		reply(w, 200, map[string]any{"data": s.view(t)})
	case method == http.MethodDelete && len(p) == 0:
		delete(s.tasks, t.GID)
		if pr := s.projects[t.Project]; pr != nil {
			pr.Tasks = slices.DeleteFunc(pr.Tasks, func(g string) bool { return g == t.GID })
			s.emit(pr.GID, "deleted", "task", t.GID, "")
		}
		reply(w, 200, map[string]any{"data": map[string]any{}})
	case method == http.MethodPost && len(p) == 1 && (p[0] == "addTag" || p[0] == "removeTag"):
		tag := str(in["tag"])
		if _, ok := s.tags[tag]; !ok {
			fail(w, 404, "tag: Unknown object: "+tag)
			return
		}
		if p[0] == "addTag" && !slices.Contains(t.Tags, tag) {
			t.Tags = append(t.Tags, tag)
		} else if p[0] == "removeTag" {
			t.Tags = slices.DeleteFunc(t.Tags, func(g string) bool { return g == tag })
		}
		s.touch(t)
		if t.Project != "" {
			s.emit(t.Project, "changed", "task", t.GID, "")
		}
		reply(w, 200, map[string]any{"data": map[string]any{}})
	case len(p) == 1 && p[0] == "subtasks" && method == http.MethodGet:
		out := []map[string]any{}
		for _, g := range s.subtasks(t) {
			out = append(out, s.view(s.tasks[g]))
		}
		reply(w, 200, map[string]any{"data": out})
	case len(p) == 1 && p[0] == "subtasks" && method == http.MethodPost:
		sub := &task{GID: s.id(), Name: str(in["name"]), Completed: in["completed"] == true, Parent: t.GID, ModifiedAt: s.tick()}
		s.tasks[sub.GID] = sub
		s.touch(t)
		if t.Project != "" {
			s.emit(t.Project, "changed", "task", t.GID, "")
		}
		reply(w, 201, map[string]any{"data": s.view(sub)})
	case len(p) == 1 && p[0] == "stories" && method == http.MethodGet:
		out := []map[string]any{}
		for _, st := range t.Stories {
			out = append(out, map[string]any{"gid": st.GID, "text": st.Text, "type": "comment", "resource_subtype": "comment_added", "created_at": st.CreatedAt, "created_by": map[string]any{"gid": st.CreatedBy}, "resource_type": "story"})
		}
		reply(w, 200, map[string]any{"data": out})
	case len(p) == 1 && p[0] == "stories" && method == http.MethodPost:
		if str(in["text"]) == "" {
			fail(w, 400, "text: Missing input")
			return
		}
		st := story{GID: s.id(), Text: str(in["text"]), CreatedBy: s.me.GID, CreatedAt: s.tick()}
		t.Stories = append(t.Stories, st)
		t.ModifiedAt = st.CreatedAt
		if t.Project != "" {
			s.emit(t.Project, "added", "story", st.GID, t.GID)
		}
		reply(w, 201, map[string]any{"data": map[string]any{"gid": st.GID, "text": st.Text, "type": "comment", "resource_subtype": "comment_added", "created_at": st.CreatedAt, "created_by": map[string]any{"gid": st.CreatedBy}, "resource_type": "story"}})
	default:
		fail(w, 404, "not served by the simulator")
	}
}

func (s *Server) subtasks(t *task) []string {
	var out []string
	for g, x := range s.tasks {
		if x.Parent == t.GID {
			out = append(out, g)
		}
	}
	slices.Sort(out)
	return out
}

// eventsRoute is GET /events?resource=&sync=: without a live token it is
// a 412 with a new one, else the events since it.
func (s *Server) eventsRoute(w http.ResponseWriter, q map[string][]string) {
	pr := s.project(w, first(q["resource"]))
	if pr == nil {
		return
	}
	tok := first(q["sync"])
	seen, ok := s.syncs[tok]
	if tok == "" || !ok {
		s.tokens++
		next := "sync-" + strconv.Itoa(s.tokens) + "-" + pr.GID
		s.syncs[next] = len(s.events[pr.GID])
		reply(w, http.StatusPreconditionFailed, map[string]any{"sync": next, "data": []any{}, "errors": []map[string]any{{"message": "Sync token invalid or too old. If you are attempting to keep resources in sync, you must fetch the full dataset for this query now and use the new sync token for the next sync."}}})
		return
	}
	evs := s.events[pr.GID][seen:]
	out := []map[string]any{}
	for _, e := range evs {
		o := map[string]any{"action": e.Action, "type": e.Type, "created_at": e.At, "resource": map[string]any{"gid": e.Resource, "resource_type": e.Type}}
		if e.Parent != "" {
			o["parent"] = map[string]any{"gid": e.Parent, "resource_type": "task"}
		}
		out = append(out, o)
	}
	s.tokens++
	next := "sync-" + strconv.Itoa(s.tokens) + "-" + pr.GID
	s.syncs[next] = len(s.events[pr.GID])
	reply(w, 200, map[string]any{"data": out, "sync": next, "has_more": false})
}
