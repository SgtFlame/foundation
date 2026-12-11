// Package hnsim is a stand-in for HN Search, the Hacker News search API by
// Algolia (hn.algolia.com/api/v1), written from its documentation for
// community.hackernews's tests (forge 63m-1): search_by_date with query,
// tags (comma for and, parentheses for or), numericFilters on
// created_at_i, hitsPerPage and page (at most 1000 hits reachable, as the
// real one), and items/<id> with the nested children. Items carry the
// tags HN Search gives: story, comment, job, show_hn and ask_hn from the
// title, author_<handle> and story_<id>. It serves no robots.txt (so
// everything is allowed) and counts the requests it answered.
package hnsim

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Item is one Hacker News item the simulator holds.
type Item struct {
	ID        int64
	Type      string // story, comment, job
	Author    string
	Title     string
	URL       string
	Text      string // HTML, as HN gives it
	Points    int
	At        time.Time
	Parent    int64
	children  []int64
	storyID   int64
	storyName string
}

// Sim is the simulator.
type Sim struct {
	mu     sync.Mutex
	items  map[int64]*Item
	next   int64
	server *httptest.Server
	// Requests counts the requests answered, by path; UserAgents are the
	// agents they came with.
	Requests   map[string]int
	UserAgents []string
}

// New starts a simulator with Seed's items.
func New() *Sim {
	s := &Sim{items: map[int64]*Item{}, next: 46250001, Requests: map[string]int{}}
	Seed(s)
	s.server = httptest.NewServer(http.HandlerFunc(s.serve))
	return s
}

// URL is the simulator's base, standing for https://hn.algolia.com/api/v1.
func (s *Sim) URL() string { return s.server.URL + "/api/v1" }

// Host is the simulator's host:port.
func (s *Sim) Host() string { return strings.TrimPrefix(s.server.URL, "http://") }

// Close stops it.
func (s *Sim) Close() { s.server.Close() }

// Add adds an item and gives its id; a comment's story is its parent's.
func (s *Sim) Add(it Item) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	it.ID = s.next
	s.next++
	if it.Parent != 0 {
		p := s.items[it.Parent]
		p.children = append(p.children, it.ID)
		it.storyID, it.storyName = p.storyID, p.storyName
		if it.storyID == 0 {
			it.storyID, it.storyName = p.ID, p.Title
		}
	}
	s.items[it.ID] = &it
	return it.ID
}

// The seeded items' ids, in the order Seed adds them.
var (
	LaunchID, ShowID, AskID, HiringID, JobID int64
)

// Seed adds a Launch HN, a Show HN, an Ask HN, December's Who is hiring
// with three companies and a reply, and a YC job post, all early in
// December 2026.
func Seed(s *Sim) {
	d := func(day, hour int) time.Time { return time.Date(2026, 12, day, hour, 0, 0, 0, time.UTC) }
	LaunchID = s.Add(Item{Type: "story", Author: "janedoe", Title: "Launch HN: Acme (YC W26) – Invoices that chase themselves", URL: "https://acme.example",
		Text: "Hi HN, I&#x27;m Jane, CTO of Acme, with my co-founder Sam.<p>We help small agencies get paid on time.", Points: 112, At: d(10, 15)})
	s.Add(Item{Type: "comment", Author: "sam_k", Parent: LaunchID, Text: "We need exactly this for our studio.", At: d(10, 16)})
	ShowID = s.Add(Item{Type: "story", Author: "mo", Title: "Show HN: Kettle – a tiny CRM for cafés", URL: "https://kettle.example", Points: 40, At: d(10, 17)})
	AskID = s.Add(Item{Type: "story", Author: "lee", Title: "Ask HN: What do you use to chase unpaid invoices?", Text: "Our agency spends a day a month on it.", Points: 23, At: d(10, 18)})
	HiringID = s.Add(Item{Type: "story", Author: "whoishiring", Title: "Ask HN: Who is hiring? (December 2026)", Text: "Please state the location and include REMOTE for remote work.", Points: 300, At: d(1, 16)})
	c := s.Add(Item{Type: "comment", Author: "bl_cto", Parent: HiringID, Text: `Brightloop | Head of Sales | Remote (US) | <a href="https:&#x2F;&#x2F;brightloop.example&#x2F;jobs" rel="nofollow">https:&#x2F;&#x2F;brightloop.example&#x2F;jo...</a><p>We are 12 people selling scheduling software to clinics.`, At: d(1, 17)})
	s.Add(Item{Type: "comment", Author: "curious", Parent: c, Text: "Is the role open to Canada?", At: d(2, 9)})
	s.Add(Item{Type: "comment", Author: "copper", Parent: HiringID, Text: "Copperline | Founding engineer | NYC | Onsite", At: d(1, 18)})
	s.Add(Item{Type: "comment", Author: "fernly", Parent: HiringID, Text: "Fernly | Customer success lead | Berlin or remote", At: d(1, 19)})
	JobID = s.Add(Item{Type: "job", Author: "acme_jobs", Title: "Acme (YC W26) is hiring a founding account executive", URL: "https://acme.example/jobs", At: d(9, 12)})
}

// tags are an item's HN Search tags.
func (s *Sim) tags(it *Item) []string {
	t := []string{it.Type, "author_" + it.Author}
	if it.Type == "story" {
		lt := strings.ToLower(it.Title)
		if strings.HasPrefix(lt, "show hn") {
			t = append(t, "show_hn")
		}
		if strings.HasPrefix(lt, "ask hn") {
			t = append(t, "ask_hn")
		}
		t = append(t, "story_"+strconv.FormatInt(it.ID, 10))
	}
	if it.storyID != 0 {
		t = append(t, "story_"+strconv.FormatInt(it.storyID, 10))
	}
	return t
}

func (s *Sim) serve(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Requests[r.URL.Path]++
	s.UserAgents = append(s.UserAgents, r.UserAgent())
	switch {
	case r.URL.Path == "/api/v1/search_by_date":
		s.search(w, r)
	case strings.HasPrefix(r.URL.Path, "/api/v1/items/"):
		id, _ := strconv.ParseInt(strings.TrimPrefix(r.URL.Path, "/api/v1/items/"), 10, 64)
		it := s.items[id]
		if it == nil {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"status":404,"error":"Not Found"}`))
			return
		}
		writeJSON(w, s.tree(it))
	default:
		http.NotFound(w, r)
	}
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Sim) tree(it *Item) map[string]any {
	kids := []any{}
	for _, c := range it.children {
		kids = append(kids, s.tree(s.items[c]))
	}
	out := map[string]any{"id": it.ID, "created_at": it.At.Format("2006-01-02T15:04:05.000Z"), "created_at_i": it.At.Unix(), "type": it.Type,
		"author": it.Author, "title": nilIf(it.Title), "url": nilIf(it.URL), "text": nilIf(it.Text), "points": nil, "parent_id": nil, "story_id": it.ID, "children": kids, "options": []any{}}
	if it.Type != "comment" {
		out["points"] = it.Points
	}
	if it.Parent != 0 {
		out["parent_id"], out["story_id"] = it.Parent, it.storyID
	}
	return out
}

func nilIf(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// matchTags reads HN Search's tags: comma-separated parts all of which
// must hold, a part in parentheses holding when any of its tags does.
func matchTags(spec string, have []string) bool {
	set := map[string]bool{}
	for _, t := range have {
		set[t] = true
	}
	for _, part := range splitTop(spec) {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if strings.HasPrefix(part, "(") && strings.HasSuffix(part, ")") {
			any := false
			for _, t := range strings.Split(part[1:len(part)-1], ",") {
				any = any || set[strings.TrimSpace(t)]
			}
			if !any {
				return false
			}
		} else if !set[part] {
			return false
		}
	}
	return true
}

func splitTop(s string) []string {
	var out []string
	depth, start := 0, 0
	for i, c := range s {
		switch c {
		case '(':
			depth++
		case ')':
			depth--
		case ',':
			if depth == 0 {
				out = append(out, s[start:i])
				start = i + 1
			}
		}
	}
	return append(out, s[start:])
}

func matchNumeric(spec string, at int64) bool {
	for _, f := range strings.Split(spec, ",") {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		for _, op := range []string{">=", "<=", ">", "<", "="} {
			name, val, ok := strings.Cut(f, op)
			if !ok || name != "created_at_i" {
				continue
			}
			v, _ := strconv.ParseInt(val, 10, 64)
			switch op {
			case ">=":
				ok = at >= v
			case "<=":
				ok = at <= v
			case ">":
				ok = at > v
			case "<":
				ok = at < v
			case "=":
				ok = at == v
			}
			if !ok {
				return false
			}
			break
		}
	}
	return true
}

func (s *Sim) search(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	per, _ := strconv.Atoi(q.Get("hitsPerPage"))
	if per <= 0 {
		per = 20
	}
	per = min(per, 1000)
	page, _ := strconv.Atoi(q.Get("page"))
	words := strings.Fields(strings.ToLower(q.Get("query")))
	var hits []*Item
	for _, it := range s.items {
		hay := strings.ToLower(it.Title + " " + it.Text + " " + it.URL)
		ok := matchTags(q.Get("tags"), s.tags(it)) && matchNumeric(q.Get("numericFilters"), it.At.Unix())
		for _, w := range words {
			ok = ok && strings.Contains(hay, w)
		}
		if ok {
			hits = append(hits, it)
		}
	}
	sort.Slice(hits, func(i, j int) bool {
		if !hits[i].At.Equal(hits[j].At) {
			return hits[i].At.After(hits[j].At)
		}
		return hits[i].ID > hits[j].ID
	})
	total := len(hits)
	if len(hits) > 1000 {
		hits = hits[:1000]
	}
	pages := (len(hits) + per - 1) / per
	out := []any{}
	for i := page * per; i < min((page+1)*per, len(hits)); i++ {
		it := hits[i]
		h := map[string]any{"objectID": strconv.FormatInt(it.ID, 10), "created_at": it.At.Format("2006-01-02T15:04:05Z"), "created_at_i": it.At.Unix(),
			"author": it.Author, "_tags": s.tags(it), "num_comments": s.count(it)}
		if it.Type == "comment" {
			h["comment_text"], h["parent_id"], h["story_id"], h["story_title"] = it.Text, it.Parent, it.storyID, it.storyName
		} else {
			h["title"], h["url"], h["points"], h["story_text"], h["story_id"] = it.Title, nilIf(it.URL), it.Points, nilIf(it.Text), it.ID
		}
		out = append(out, h)
	}
	writeJSON(w, map[string]any{"hits": out, "nbHits": total, "page": page, "nbPages": pages, "hitsPerPage": per, "query": q.Get("query"), "params": r.URL.RawQuery})
}

func (s *Sim) count(it *Item) int {
	n := 0
	for _, c := range it.children {
		n += 1 + s.count(s.items[c])
	}
	return n
}
