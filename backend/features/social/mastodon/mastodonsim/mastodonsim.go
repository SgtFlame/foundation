// Package mastodonsim is a pretend Mastodon instance for social.mastodon's
// tests (forge 62h-2b), written from Mastodon's API reference for the
// methods the type uses: verify_credentials, /api/v2/instance,
// /api/v2/media with /api/v1/media/:id, and posting, reading and deleting
// statuses. It checks what an instance checks (the bearer token, the
// length with links as 23 characters, four images, media finished
// processing before it is attached, the Idempotency-Key kept an hour) and
// lets a test have people engage and fail calls.
package mastodonsim

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// The account the instance holds.
const (
	Token    = "mastodon-token"
	Username = "axiom"
)

// Status is a stored status.
type Status struct {
	ID, Text, Key      string
	Media              []string
	Favourites, Boosts int
	Replies            int
	Created            time.Time
}

type media struct {
	desc      string
	processed bool
}

type failure struct{ times, status int }

// Options shape the instance: MaxCharacters (500), Processing makes each
// image take one extra ask before it is processed.
type Options struct {
	MaxCharacters int
	Processing    bool
	// Followers is the account's followers_count.
	Followers int
}

// Server is the pretend instance.
type Server struct {
	mu       sync.Mutex
	o        Options
	base     string
	statuses map[string]*Status
	keys     map[string]string
	media    map[string]*media
	fails    map[string]*failure
	n        int
	// Calls counts requests by "METHOD path pattern".
	Calls map[string]int
}

// New makes an empty instance.
func New(o Options) *Server {
	if o.MaxCharacters == 0 {
		o.MaxCharacters = 500
	}
	return &Server{o: o, statuses: map[string]*Status{}, keys: map[string]string{}, media: map[string]*media{}, fails: map[string]*failure{}, Calls: map[string]int{}}
}

// SetBase is the instance's own address, for status URLs.
func (s *Server) SetBase(b string) { s.mu.Lock(); s.base = b; s.mu.Unlock() }

// Fail makes the next times requests of a route ("POST /api/v1/statuses")
// answer status.
func (s *Server) Fail(route string, times, status int) {
	s.mu.Lock()
	s.fails[route] = &failure{times, status}
	s.mu.Unlock()
}

// Engage adds to a status's counts.
func (s *Server) Engage(id string, favourites, boosts, replies int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.statuses[id]
	if st == nil {
		return false
	}
	st.Favourites += favourites
	st.Boosts += boosts
	st.Replies += replies
	return true
}

// Statuses are the stored statuses by id.
func (s *Server) Statuses() map[string]Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]Status{}
	for k, v := range s.statuses {
		out[k] = *v
	}
	return out
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func merr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

var linkRe = regexp.MustCompile(`https?://[^\s<>"]+`)

func (s *Server) view(st *Status) map[string]any {
	var ms []any
	for _, id := range st.Media {
		ms = append(ms, map[string]any{"id": id, "type": "image", "url": s.base + "/media/" + id, "description": s.media[id].desc})
	}
	if ms == nil {
		ms = []any{}
	}
	return map[string]any{"id": st.ID, "url": s.base + "/@" + Username + "/" + st.ID, "created_at": st.Created.Format(time.RFC3339),
		"content": "<p>" + st.Text + "</p>", "visibility": "public", "media_attachments": ms,
		"favourites_count": st.Favourites, "reblogs_count": st.Boosts, "replies_count": st.Replies, "account": map[string]string{"id": "1", "username": Username}}
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	path := r.URL.Path
	pattern := path
	for _, p := range []string{"/api/v1/statuses/", "/api/v1/media/"} {
		if strings.HasPrefix(path, p) {
			pattern = p + ":id"
		}
	}
	route := r.Method + " " + pattern
	s.Calls[route]++
	if f := s.fails[route]; f != nil && f.times > 0 {
		f.times--
		if f.status == http.StatusTooManyRequests {
			w.Header().Set("Retry-After", "5")
		}
		merr(w, f.status, "failed as asked")
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+Token {
		merr(w, http.StatusUnauthorized, "The access token is invalid")
		return
	}
	switch {
	case route == "GET /api/v1/accounts/verify_credentials":
		writeJSON(w, 200, map[string]any{"id": "1", "username": Username, "acct": Username, "display_name": "Axiom", "url": s.base + "/@" + Username, "followers_count": s.o.Followers})
	case route == "GET /api/v2/instance":
		writeJSON(w, 200, map[string]any{"domain": "example", "configuration": map[string]any{
			"statuses":          map[string]int{"max_characters": s.o.MaxCharacters, "max_media_attachments": 4, "characters_reserved_per_url": 23},
			"media_attachments": map[string]any{"image_size_limit": 16777216, "supported_mime_types": []string{"image/png", "image/jpeg", "image/gif", "image/webp"}}}})
	case route == "POST /api/v2/media":
		if err := r.ParseMultipartForm(32 << 20); err != nil {
			merr(w, http.StatusUnprocessableEntity, "Validation failed: File can't be blank")
			return
		}
		f, h, err := r.FormFile("file")
		if err != nil {
			merr(w, http.StatusUnprocessableEntity, "Validation failed: File can't be blank")
			return
		}
		b, _ := io.ReadAll(f)
		if len(b) == 0 || !strings.HasPrefix(h.Header.Get("Content-Type"), "image/") {
			merr(w, http.StatusUnprocessableEntity, "Validation failed: File has contents that are not what they are reported to be")
			return
		}
		s.n++
		id := fmt.Sprintf("m%d", s.n)
		s.media[id] = &media{desc: r.FormValue("description"), processed: !s.o.Processing}
		if s.o.Processing {
			writeJSON(w, http.StatusAccepted, map[string]any{"id": id, "type": "image", "url": nil, "description": s.media[id].desc})
			return
		}
		writeJSON(w, 200, map[string]any{"id": id, "type": "image", "url": s.base + "/media/" + id, "description": s.media[id].desc})
	case route == "GET /api/v1/media/:id":
		id := strings.TrimPrefix(path, "/api/v1/media/")
		m := s.media[id]
		if m == nil {
			merr(w, http.StatusNotFound, "Record not found")
			return
		}
		if !m.processed {
			m.processed = true
			writeJSON(w, http.StatusPartialContent, map[string]any{"id": id, "url": nil})
			return
		}
		writeJSON(w, 200, map[string]any{"id": id, "url": s.base + "/media/" + id, "description": m.desc})
	case route == "POST /api/v1/statuses":
		if id, ok := s.keys[r.Header.Get("Idempotency-Key")]; ok && r.Header.Get("Idempotency-Key") != "" {
			writeJSON(w, 200, s.view(s.statuses[id]))
			return
		}
		var in struct {
			Status     string   `json:"status"`
			MediaIDs   []string `json:"media_ids"`
			Visibility string   `json:"visibility"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		n := utf8.RuneCountInString(linkRe.ReplaceAllString(in.Status, "")) + 23*len(linkRe.FindAllString(in.Status, -1))
		if n > s.o.MaxCharacters {
			merr(w, http.StatusUnprocessableEntity, fmt.Sprintf("Validation failed: Text character limit of %d exceeded", s.o.MaxCharacters))
			return
		}
		if len(in.MediaIDs) > 4 {
			merr(w, http.StatusUnprocessableEntity, "Validation failed: Media attachments too many")
			return
		}
		for _, id := range in.MediaIDs {
			m := s.media[id]
			if m == nil {
				merr(w, http.StatusUnprocessableEntity, "Validation failed: unknown media")
				return
			}
			if !m.processed {
				merr(w, http.StatusUnprocessableEntity, "Cannot attach files that have not finished processing. Try again in a moment!")
				return
			}
		}
		if strings.TrimSpace(in.Status) == "" && len(in.MediaIDs) == 0 {
			merr(w, http.StatusUnprocessableEntity, "Validation failed: Text can't be blank")
			return
		}
		s.n++
		id := fmt.Sprintf("1100%d", s.n)
		s.statuses[id] = &Status{ID: id, Text: in.Status, Key: r.Header.Get("Idempotency-Key"), Media: in.MediaIDs, Created: time.Now().UTC()}
		if k := r.Header.Get("Idempotency-Key"); k != "" {
			s.keys[k] = id
		}
		writeJSON(w, 200, s.view(s.statuses[id]))
	case route == "GET /api/v1/statuses/:id":
		st := s.statuses[strings.TrimPrefix(path, "/api/v1/statuses/")]
		if st == nil {
			merr(w, http.StatusNotFound, "Record not found")
			return
		}
		writeJSON(w, 200, s.view(st))
	case route == "DELETE /api/v1/statuses/:id":
		id := strings.TrimPrefix(path, "/api/v1/statuses/")
		st := s.statuses[id]
		if st == nil {
			merr(w, http.StatusNotFound, "Record not found")
			return
		}
		delete(s.statuses, id)
		writeJSON(w, 200, s.view(st))
	default:
		merr(w, http.StatusNotFound, "Not found: "+route)
	}
}
