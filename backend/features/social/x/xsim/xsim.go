// Package xsim is a pretend X API v2 for social.x's tests (forge 62h-3b),
// written from X's API references for the calls the type makes:
// /2/users/me, /2/media/upload, /2/media/metadata, POST /2/tweets,
// DELETE /2/tweets/<id> and GET /2/tweets?ids=. It checks what the real
// API checks (the bearer token, a text of at most 280 weighted
// characters, at most 4 media ids each uploaded by the account, no
// duplicate of a recent post's text, at most 100 ids, non_public_metrics
// only for the account's own posts) and lets a test have people engage,
// set the followers, expire the token, spend the app's credits and fail
// calls.
package xsim

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// The account the server holds.
const (
	Token    = "x-token"
	UserID   = "2244994945"
	Username = "harborbakery"
	Name     = "Harbor Bakery"
)

// Post is a stored post.
type Post struct {
	ID, Text, Author string
	Media            []string
	Alts             []string
	Likes, Reposts   int
	Replies, Quotes  int
	Impressions      int
	Clicks           int
	Deleted          bool
}

type media struct {
	id, alt, category string
	size              int
}

type failure struct{ times, status int }

// Server is the pretend API.
type Server struct {
	mu        sync.Mutex
	posts     map[string]*Post
	media     map[string]*media
	followers int
	expired   bool
	broke     bool
	fails     map[string]*failure
	n         int
	// Calls counts requests by kind (me, upload, metadata, create,
	// delete, lookup).
	Calls map[string]int
}

// New makes an empty server.
func New() *Server {
	return &Server{posts: map[string]*Post{}, media: map[string]*media{}, followers: 1200, fails: map[string]*failure{}, Calls: map[string]int{}}
}

// Engage adds likes and reposts to a post, and as many impressions; false
// when there is none.
func (s *Server) Engage(id string, likes, reposts int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.posts[id]
	if p == nil {
		return false
	}
	p.Likes += likes
	p.Reposts += reposts
	p.Impressions += likes + reposts
	p.Clicks++
	return true
}

// SetFollowers sets the account's followers.
func (s *Server) SetFollowers(n int) { s.mu.Lock(); s.followers = n; s.mu.Unlock() }

// AddPost adds another account's post.
func (s *Server) AddPost(id, author, text string) {
	s.mu.Lock()
	s.posts[id] = &Post{ID: id, Author: author, Text: text}
	s.mu.Unlock()
}

// Expire makes the token refused until Renew.
func (s *Server) Expire() { s.mu.Lock(); s.expired = true; s.mu.Unlock() }

// Renew accepts the token again.
func (s *Server) Renew() { s.mu.Lock(); s.expired = false; s.mu.Unlock() }

// Broke spends the app's credits (402) until Renew is called with false.
func (s *Server) Broke(b bool) { s.mu.Lock(); s.broke = b; s.mu.Unlock() }

// Fail makes the next times calls of kind fail with the HTTP status.
func (s *Server) Fail(kind string, times, status int) {
	s.mu.Lock()
	s.fails[kind] = &failure{times, status}
	s.mu.Unlock()
}

// Posts are the account's posts, deleted ones included.
func (s *Server) Posts() []Post {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Post
	for _, p := range s.posts {
		if p.Author == UserID {
			out = append(out, *p)
		}
	}
	return out
}

func problem(w http.ResponseWriter, status int, title, detail string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"title": title, "detail": detail, "type": "about:blank", "status": status})
}

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func kindOf(r *http.Request) string {
	p := r.URL.Path
	switch {
	case p == "/2/users/me" && r.Method == http.MethodGet:
		return "me"
	case p == "/2/media/upload" && r.Method == http.MethodPost:
		return "upload"
	case p == "/2/media/metadata" && r.Method == http.MethodPost:
		return "metadata"
	case p == "/2/tweets" && r.Method == http.MethodPost:
		return "create"
	case p == "/2/tweets" && r.Method == http.MethodGet:
		return "lookup"
	case strings.HasPrefix(p, "/2/tweets/") && r.Method == http.MethodDelete:
		return "delete"
	}
	return "unknown"
}

// weighted is X's count (as social/x.Weighted, written again here from
// X's counting rules).
func weighted(s string) int {
	n := 0
	for _, f := range strings.Fields(s) {
		if strings.HasPrefix(f, "http://") || strings.HasPrefix(f, "https://") {
			n += 23 - len([]rune(f))
		}
	}
	for _, r := range s {
		if r <= 4351 || (r >= 8192 && r <= 8205) || (r >= 8208 && r <= 8223) || (r >= 8242 && r <= 8247) {
			n++
		} else {
			n += 2
		}
	}
	return n
}

// ServeHTTP serves the API.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	kind := kindOf(r)
	s.Calls[kind]++
	if kind == "unknown" {
		problem(w, http.StatusNotFound, "Not Found", "no such endpoint")
		return
	}
	if f := s.fails[kind]; f != nil && f.times > 0 {
		f.times--
		if f.status == http.StatusTooManyRequests {
			w.Header().Set("x-rate-limit-reset", fmt.Sprint(time.Now().Add(30*time.Second).Unix()))
			problem(w, f.status, "Too Many Requests", "Too Many Requests")
			return
		}
		problem(w, f.status, "Scripted", "scripted failure")
		return
	}
	if s.expired || r.Header.Get("Authorization") != "Bearer "+Token {
		problem(w, http.StatusUnauthorized, "Unauthorized", "Unauthorized")
		return
	}
	if s.broke {
		problem(w, http.StatusPaymentRequired, "CreditsDepleted", "Your enrolled account does not have any credits to fulfill this request.")
		return
	}
	switch kind {
	case "me":
		reply(w, 200, map[string]any{"data": map[string]any{"id": UserID, "name": Name, "username": Username, "public_metrics": map[string]any{"followers_count": s.followers, "following_count": 80, "tweet_count": len(s.posts), "listed_count": 3}}})
	case "upload":
		if err := r.ParseMultipartForm(8 << 20); err != nil {
			problem(w, http.StatusBadRequest, "Invalid Request", "cannot read the upload")
			return
		}
		f, h, err := r.FormFile("media")
		if err != nil {
			problem(w, http.StatusBadRequest, "Invalid Request", "media is required")
			return
		}
		data, _ := io.ReadAll(f)
		if len(data) == 0 || !strings.HasPrefix(h.Header.Get("Content-Type"), "image/") || r.FormValue("media_category") != "tweet_image" {
			problem(w, http.StatusBadRequest, "Invalid Request", "an image with media_category tweet_image is required")
			return
		}
		s.n++
		m := &media{id: fmt.Sprintf("17%017d", s.n), category: "tweet_image", size: len(data)}
		s.media[m.id] = m
		reply(w, 200, map[string]any{"data": map[string]any{"id": m.id, "media_key": "3_" + m.id, "size": m.size, "expires_after_secs": 86400}})
	case "metadata":
		var in struct {
			ID       string `json:"id"`
			Metadata struct {
				Alt struct {
					Text string `json:"text"`
				} `json:"alt_text"`
			} `json:"metadata"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		m := s.media[in.ID]
		if m == nil || len([]rune(in.Metadata.Alt.Text)) > 1000 {
			problem(w, http.StatusBadRequest, "Invalid Request", "no such media, or alt text over 1000 characters")
			return
		}
		m.alt = in.Metadata.Alt.Text
		reply(w, 200, map[string]any{"data": map[string]any{"id": in.ID, "associated_metadata": true}})
	case "create":
		var in struct {
			Text  string `json:"text"`
			Media *struct {
				IDs []string `json:"media_ids"`
			} `json:"media"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			problem(w, http.StatusBadRequest, "Invalid Request", err.Error())
			return
		}
		if weighted(in.Text) > 280 {
			problem(w, http.StatusBadRequest, "Invalid Request", "text is too long")
			return
		}
		p := &Post{Text: in.Text, Author: UserID}
		if in.Media != nil {
			if len(in.Media.IDs) == 0 || len(in.Media.IDs) > 4 {
				problem(w, http.StatusBadRequest, "Invalid Request", "media_ids takes 1 to 4 ids")
				return
			}
			for _, id := range in.Media.IDs {
				m := s.media[id]
				if m == nil {
					problem(w, http.StatusBadRequest, "Invalid Request", "Your media IDs are invalid.")
					return
				}
				p.Media, p.Alts = append(p.Media, id), append(p.Alts, m.alt)
			}
		}
		if p.Text == "" && len(p.Media) == 0 {
			problem(w, http.StatusBadRequest, "Invalid Request", "text or media is required")
			return
		}
		for _, q := range s.posts {
			if q.Author == UserID && !q.Deleted && q.Text != "" && q.Text == p.Text {
				problem(w, http.StatusForbidden, "Forbidden", "You are not allowed to create a Tweet with duplicate content.")
				return
			}
		}
		s.n++
		p.ID = fmt.Sprintf("18%017d", s.n)
		s.posts[p.ID] = p
		reply(w, 201, map[string]any{"data": map[string]any{"id": p.ID, "text": p.Text, "edit_history_tweet_ids": []string{p.ID}}})
	case "delete":
		id := strings.TrimPrefix(r.URL.Path, "/2/tweets/")
		p := s.posts[id]
		if p == nil || p.Deleted {
			reply(w, 200, map[string]any{"data": map[string]any{"deleted": false}})
			return
		}
		if p.Author != UserID {
			problem(w, http.StatusForbidden, "Forbidden", "You are not authorized to delete this Tweet.")
			return
		}
		p.Deleted = true
		reply(w, 200, map[string]any{"data": map[string]any{"deleted": true}})
	case "lookup":
		ids := strings.Split(r.URL.Query().Get("ids"), ",")
		if len(ids) == 0 || len(ids) > 100 || ids[0] == "" {
			problem(w, http.StatusBadRequest, "Invalid Request", "ids takes 1 to 100 ids")
			return
		}
		fields := strings.Split(r.URL.Query().Get("tweet.fields"), ",")
		nonPublic := false
		for _, f := range fields {
			nonPublic = nonPublic || f == "non_public_metrics"
		}
		var data, errs []any
		for _, id := range ids {
			p := s.posts[id]
			if p == nil || p.Deleted {
				errs = append(errs, map[string]any{"value": id, "detail": "Could not find tweet with ids: [" + id + "].", "title": "Not Found Error", "resource_type": "tweet", "parameter": "ids", "resource_id": id, "type": "https://api.twitter.com/2/problems/resource-not-found"})
				continue
			}
			if nonPublic && p.Author != UserID {
				problem(w, http.StatusBadRequest, "Invalid Request", "non_public_metrics is available only for the authenticating user's own Tweets")
				return
			}
			t := map[string]any{"id": p.ID, "text": p.Text, "public_metrics": map[string]any{"retweet_count": p.Reposts, "reply_count": p.Replies, "like_count": p.Likes, "quote_count": p.Quotes, "bookmark_count": 0, "impression_count": p.Impressions}}
			if nonPublic {
				t["non_public_metrics"] = map[string]any{"impression_count": p.Impressions, "url_link_clicks": p.Clicks, "user_profile_clicks": 0}
			}
			data = append(data, t)
		}
		out := map[string]any{}
		if data != nil {
			out["data"] = data
		}
		if errs != nil {
			out["errors"] = errs
		}
		reply(w, 200, out)
	}
}
