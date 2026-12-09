// Package ayrsharesim is a pretend Ayrshare API for social.ayrshare's tests
// (forge 66d-2b), written from Ayrshare's API reference for the calls the
// type makes: GET /api/user, POST /api/media/upload (a base64 data URI),
// POST and DELETE /api/post, POST /api/analytics/post and
// /api/analytics/social. It checks what the service checks (the Bearer
// API key, a Profile-Key it knows, LinkedIn linked to the profile, at
// most 3,000 characters and 9 media addresses it serves, a used
// idempotencyKey refused) and lets a test have people engage, set the
// page's followers and fail calls.
//
// Ayrshare does not document the error a used idempotencyKey gets; this
// server answers 400 with a message naming the key, which the type reads.
package ayrsharesim

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"unicode/utf8"
)

// The account the server holds.
const (
	APIKey     = "ayr-key"
	ProfileKey = "client-profile"
	PageName   = "Harbor Bakery"
	PageUser   = "harbor-bakery"
)

// Options shape the server: NotLinked leaves the profile without a
// LinkedIn account; Personal links a personal profile, not a company page.
type Options struct {
	NotLinked bool
	Personal  bool
}

// Post is a stored post.
type Post struct {
	ID, Text, Key, LinkedInID string
	Media, Alts               []string
	Likes, Comments, Shares   int
	Impressions, Clicks       int
	Deleted                   bool
}

// Server is the pretend API.
type Server struct {
	o    Options
	mu   sync.Mutex
	base string
	n    int

	posts     map[string]*Post
	keys      map[string]string
	media     map[string]bool
	followers int
	fails     map[string]failure
	// Calls counts requests by "METHOD path".
	Calls map[string]int
}

type failure struct {
	times, status int
	msg           string
}

// New makes a server.
func New(o Options) *Server {
	return &Server{o: o, posts: map[string]*Post{}, keys: map[string]string{}, media: map[string]bool{}, followers: 812, fails: map[string]failure{}, Calls: map[string]int{}}
}

// SetBase tells the server its own address, for the media addresses it
// gives.
func (s *Server) SetBase(u string) { s.mu.Lock(); s.base = u; s.mu.Unlock() }

// Engage adds likes, comments and shares to a post, with an impression
// each; false when there is no such post.
func (s *Server) Engage(id string, likes, shares, comments int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.posts[id]
	if p == nil || p.Deleted {
		return false
	}
	p.Likes += likes
	p.Shares += shares
	p.Comments += comments
	p.Impressions += likes + shares + comments
	return true
}

// SetFollowers sets the page's followers now.
func (s *Server) SetFollowers(n int) { s.mu.Lock(); s.followers = n; s.mu.Unlock() }

// Fail makes the next times requests of kind ("POST /api/post") answer
// status with msg.
func (s *Server) Fail(kind string, times, status int, msg string) {
	s.mu.Lock()
	s.fails[kind] = failure{times, status, msg}
	s.mu.Unlock()
}

// Post gives a stored post by Ayrshare id.
func (s *Server) Post(id string) (Post, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.posts[id]
	if p == nil {
		return Post{}, false
	}
	return *p, true
}

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func refuse(w http.ResponseWriter, status, code int, msg string) {
	reply(w, status, map[string]any{"action": "request", "status": "error", "code": code, "message": msg})
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	kind := r.Method + " " + r.URL.Path
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Calls[kind]++
	if f, ok := s.fails[kind]; ok && f.times > 0 {
		f.times--
		s.fails[kind] = f
		refuse(w, f.status, 0, f.msg)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/media/") && r.Method == http.MethodGet {
		if !s.media[strings.TrimPrefix(r.URL.Path, "/media/")] {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+APIKey {
		refuse(w, http.StatusUnauthorized, 102, "API Key not valid.")
		return
	}
	if pk := r.Header.Get("Profile-Key"); pk != "" && pk != ProfileKey {
		refuse(w, http.StatusForbidden, 144, "Some profiles not found. Please verify the Profile Keys.")
		return
	}
	var body map[string]json.RawMessage
	if r.Body != nil && r.Method != http.MethodGet {
		_ = json.NewDecoder(r.Body).Decode(&body)
	}
	str := func(k string) string {
		var v string
		_ = json.Unmarshal(body[k], &v)
		return v
	}
	list := func(k string) []string {
		var v []string
		_ = json.Unmarshal(body[k], &v)
		return v
	}
	linked := func() bool {
		if s.o.NotLinked {
			refuse(w, http.StatusBadRequest, 169, "Linkedin does not seem to be linked with Ayrshare. Please link LinkedIn in the Social Accounts page.")
			return false
		}
		return true
	}
	switch kind {
	case "GET /api/user":
		names := []map[string]any{}
		active := []string{}
		if !s.o.NotLinked {
			typ := "corporate"
			if s.o.Personal {
				typ = "personal"
			}
			active = append(active, "linkedin")
			names = append(names, map[string]any{"platform": "linkedin", "displayName": PageName, "username": PageUser, "id": "urn:li:organization:5550001", "profileUrl": "https://www.linkedin.com/company/" + PageUser, "type": typ, "refreshDaysRemaining": 300, "refreshRequired": nil})
		}
		reply(w, 200, map[string]any{"activeSocialAccounts": active, "displayNames": names, "monthlyPostCount": len(s.posts), "refId": "ref-1"})
	case "POST /api/media/upload":
		file := str("file")
		if !strings.HasPrefix(file, "data:image/") || !strings.Contains(file, ";base64,") {
			refuse(w, http.StatusBadRequest, 101, "The file must be multipart form data or a Base64 data URI.")
			return
		}
		s.n++
		id := fmt.Sprintf("m%04d-png", s.n)
		s.media[id] = true
		reply(w, 200, map[string]any{"id": id, "url": s.base + "/media/" + id, "fileName": str("fileName"), "description": str("description")})
	case "POST /api/post":
		if !linked() {
			return
		}
		platforms := list("platforms")
		if len(platforms) != 1 || platforms[0] != "linkedin" {
			refuse(w, http.StatusBadRequest, 101, "platforms must name linkedin.")
			return
		}
		text, key, media := str("post"), str("idempotencyKey"), list("mediaUrls")
		if key != "" {
			if _, used := s.keys[key]; used {
				refuse(w, http.StatusBadRequest, 137, "Duplicate idempotencyKey: a post with this idempotencyKey was already sent.")
				return
			}
		}
		if utf8.RuneCountInString(text) > 3000 {
			reply(w, 400, map[string]any{"status": "error", "errors": []any{map[string]any{"action": "post", "status": "error", "code": 170, "message": "LinkedIn posts are limited to 3,000 characters.", "platform": "linkedin"}}, "postIds": []any{}})
			return
		}
		if len(media) > 9 {
			refuse(w, http.StatusBadRequest, 171, "LinkedIn takes up to 9 image URLs.")
			return
		}
		for _, u := range media {
			if !strings.HasPrefix(u, s.base+"/media/") || !s.media[strings.TrimPrefix(u, s.base+"/media/")] {
				refuse(w, http.StatusBadRequest, 138, "Media URL is not reachable: "+u)
				return
			}
		}
		var opts struct {
			AltText []string `json:"altText"`
		}
		_ = json.Unmarshal(body["linkedInOptions"], &opts)
		s.n++
		id := fmt.Sprintf("ayr%06d", s.n)
		li := fmt.Sprintf("urn:li:share:7%015d", s.n)
		s.posts[id] = &Post{ID: id, Text: text, Key: key, LinkedInID: li, Media: media, Alts: opts.AltText}
		if key != "" {
			s.keys[key] = id
		}
		reply(w, 200, map[string]any{"status": "success", "errors": []any{}, "id": id, "refId": "ref-1", "post": text, "postIds": []any{map[string]any{"status": "success", "id": li, "postUrl": "https://www.linkedin.com/feed/update/" + li, "platform": "linkedin"}}})
	case "DELETE /api/post":
		p := s.posts[str("id")]
		if p == nil {
			refuse(w, http.StatusBadRequest, 114, "Delete id not found.")
			return
		}
		if p.Deleted {
			refuse(w, http.StatusBadRequest, 383, "The post is already deleted.")
			return
		}
		p.Deleted = true
		reply(w, 200, map[string]any{"status": "success", "linkedin": map[string]any{"action": "delete", "status": "success", "id": p.LinkedInID}})
	case "POST /api/analytics/post":
		p := s.posts[str("id")]
		if p == nil || p.Deleted {
			refuse(w, http.StatusNotFound, 186, "Post not found.")
			return
		}
		reply(w, 200, map[string]any{"status": "success", "id": p.ID, "linkedin": map[string]any{"id": p.LinkedInID, "postUrl": "https://www.linkedin.com/feed/update/" + p.LinkedInID, "type": "corporate", "analytics": map[string]any{
			"likeCount": p.Likes, "commentCount": p.Comments, "shareCount": p.Shares, "impressionCount": p.Impressions, "uniqueImpressionsCount": p.Impressions, "clickCount": p.Clicks, "engagement": p.Likes + p.Comments + p.Shares + p.Clicks,
		}}})
	case "POST /api/analytics/social":
		if !linked() {
			return
		}
		analytics := map[string]any{"followers": map[string]any{"organicFollowerCount": s.followers, "paidFollowerCount": 0, "totalFollowerCount": s.followers}, "impressionCount": 264, "likeCount": 12}
		if s.o.Personal {
			analytics = map[string]any{"followersCount": s.followers, "followersDaily": []any{}, "impressionCount": 98, "likeCount": 4}
		}
		reply(w, 200, map[string]any{"status": "success", "linkedin": map[string]any{"analytics": analytics}})
	default:
		refuse(w, http.StatusNotFound, 404, "No such endpoint: "+kind)
	}
}
