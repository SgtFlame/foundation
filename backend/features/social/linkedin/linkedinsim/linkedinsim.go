// Package linkedinsim is a pretend LinkedIn API for social.linkedin's
// tests (forge 62h-3a), written from LinkedIn's references for the calls
// the type makes: /v2/userinfo, /rest/images?action=initializeUpload with
// the upload PUT, POST /rest/posts (the id in x-restli-id), GET and
// DELETE /rest/posts/<urn>. It checks what the real API checks (the
// bearer token, LinkedIn-Version and X-Restli-Protocol-Version on /rest,
// the author and image owner being the member, images uploaded before a
// post names them, 2 to 20 images in a multiImage, commentary of at most
// 3,000 characters) and, as for an app with only w_member_social, refuses
// to read a post (403) unless ReadPosts. A test may expire the token and
// fail calls.
package linkedinsim

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"unicode/utf8"
)

// The member the server holds.
const (
	Token  = "li-token"
	Sub    = "782bbtaQ"
	Name   = "Ann Example"
	Person = "urn:li:person:" + Sub
)

// Options shape the server: ReadPosts lets the token read posts (as
// r_member_social would).
type Options struct {
	ReadPosts bool
}

// Post is a stored post.
type Post struct {
	URN, Commentary string
	Images          []string
	Alts            []string
	Deleted         bool
}

type image struct {
	urn, owner string
	data       []byte
}

type failure struct{ times, status int }

// Server is the pretend API.
type Server struct {
	o       Options
	mu      sync.Mutex
	base    string
	posts   map[string]*Post
	images  map[string]*image // by upload id
	byURN   map[string]*image
	expired bool
	fails   map[string]*failure
	n       int
	// Calls counts requests by kind (userinfo, initializeUpload, upload,
	// create, get, delete).
	Calls map[string]int
}

// New makes an empty server.
func New(o Options) *Server {
	return &Server{o: o, posts: map[string]*Post{}, images: map[string]*image{}, byURN: map[string]*image{}, fails: map[string]*failure{}, Calls: map[string]int{}}
}

// SetBase sets the address upload URLs point at (the httptest server's).
func (s *Server) SetBase(base string) { s.mu.Lock(); s.base = base; s.mu.Unlock() }

// Expire makes the token refused (401 REVOKED_ACCESS_TOKEN) until Renew.
func (s *Server) Expire() { s.mu.Lock(); s.expired = true; s.mu.Unlock() }

// Renew accepts the token again.
func (s *Server) Renew() { s.mu.Lock(); s.expired = false; s.mu.Unlock() }

// Fail makes the next times calls of kind fail with the HTTP status.
func (s *Server) Fail(kind string, times, status int) {
	s.mu.Lock()
	s.fails[kind] = &failure{times, status}
	s.mu.Unlock()
}

// Posts are the member's posts, deleted ones included.
func (s *Server) Posts() []Post {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Post
	for _, p := range s.posts {
		out = append(out, *p)
	}
	return out
}

func fail(w http.ResponseWriter, status, service int, code, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"status": status, "serviceErrorCode": service, "code": code, "message": msg})
}

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) kindOf(r *http.Request) string {
	p := r.URL.Path
	switch {
	case p == "/v2/userinfo" && r.Method == http.MethodGet:
		return "userinfo"
	case p == "/rest/images" && r.Method == http.MethodPost && r.URL.Query().Get("action") == "initializeUpload":
		return "initializeUpload"
	case strings.HasPrefix(p, "/upload/") && r.Method == http.MethodPut:
		return "upload"
	case p == "/rest/posts" && r.Method == http.MethodPost:
		return "create"
	case strings.HasPrefix(p, "/rest/posts/") && r.Method == http.MethodGet:
		return "get"
	case strings.HasPrefix(p, "/rest/posts/") && r.Method == http.MethodDelete:
		return "delete"
	}
	return "unknown"
}

// ServeHTTP serves the API.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	kind := s.kindOf(r)
	s.Calls[kind]++
	if kind == "unknown" {
		fail(w, http.StatusNotFound, 0, "NOT_FOUND", "no such resource")
		return
	}
	if f := s.fails[kind]; f != nil && f.times > 0 {
		f.times--
		if f.status == http.StatusTooManyRequests {
			w.Header().Set("Retry-After", "7")
		}
		fail(w, f.status, 0, "SCRIPTED", "scripted failure")
		return
	}
	if s.expired {
		fail(w, http.StatusUnauthorized, 65601, "REVOKED_ACCESS_TOKEN", "The token used in the request has been revoked by the user")
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+Token {
		fail(w, http.StatusUnauthorized, 65600, "INVALID_ACCESS_TOKEN", "Invalid access token")
		return
	}
	if strings.HasPrefix(r.URL.Path, "/rest/") {
		if v := r.Header.Get("LinkedIn-Version"); len(v) != 6 {
			fail(w, http.StatusBadRequest, 0, "VERSION_MISSING", "A version must be present. Please specify a version by adding the LinkedIn-Version header.")
			return
		}
		if r.Header.Get("X-Restli-Protocol-Version") != "2.0.0" {
			fail(w, http.StatusBadRequest, 0, "PROTOCOL", "X-Restli-Protocol-Version 2.0.0 is required")
			return
		}
	}
	switch kind {
	case "userinfo":
		reply(w, 200, map[string]any{"sub": Sub, "name": Name, "given_name": "Ann", "family_name": "Example", "picture": "https://media.licdn.com/dms/image/ann.jpg"})
	case "initializeUpload":
		var in struct {
			Req struct {
				Owner string `json:"owner"`
			} `json:"initializeUploadRequest"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		if in.Req.Owner != Person {
			fail(w, http.StatusForbidden, 100, "ACCESS_DENIED", "Not enough permissions to upload for owner "+in.Req.Owner)
			return
		}
		s.n++
		id := fmt.Sprintf("u%d", s.n)
		im := &image{urn: fmt.Sprintf("urn:li:image:C4E10AQ%06d", s.n), owner: in.Req.Owner}
		s.images[id] = im
		s.byURN[im.urn] = im
		reply(w, 200, map[string]any{"value": map[string]any{"uploadUrlExpiresAt": 1765400000000, "uploadUrl": s.base + "/upload/" + id, "image": im.urn}})
	case "upload":
		im := s.images[strings.TrimPrefix(r.URL.Path, "/upload/")]
		data, _ := io.ReadAll(r.Body)
		if im == nil || len(data) == 0 {
			fail(w, http.StatusBadRequest, 0, "UPLOAD", "no such upload, or an empty body")
			return
		}
		im.data = data
		w.WriteHeader(http.StatusCreated)
	case "create":
		s.create(w, r)
	case "get", "delete":
		urn, err := url.PathUnescape(strings.TrimPrefix(r.URL.EscapedPath(), "/rest/posts/"))
		p := s.posts[urn]
		if err != nil || p == nil || p.Deleted {
			fail(w, http.StatusNotFound, 0, "NOT_FOUND", "Post not found")
			return
		}
		if kind == "delete" {
			p.Deleted = true
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if !s.o.ReadPosts {
			fail(w, http.StatusForbidden, 100, "ACCESS_DENIED", "Not enough permissions to access: partnerApiPostsExternal.GET.20261101")
			return
		}
		reply(w, 200, map[string]any{"id": p.URN, "author": Person, "commentary": p.Commentary, "lifecycleState": "PUBLISHED"})
	}
}

func (s *Server) create(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Author       string `json:"author"`
		Commentary   string `json:"commentary"`
		Visibility   string `json:"visibility"`
		Lifecycle    string `json:"lifecycleState"`
		Distribution *struct {
			Feed string `json:"feedDistribution"`
		} `json:"distribution"`
		Content *struct {
			Media *struct {
				ID  string `json:"id"`
				Alt string `json:"altText"`
			} `json:"media"`
			Multi *struct {
				Images []struct {
					ID  string `json:"id"`
					Alt string `json:"altText"`
				} `json:"images"`
			} `json:"multiImage"`
		} `json:"content"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		fail(w, http.StatusBadRequest, 0, "BAD_JSON", err.Error())
		return
	}
	switch {
	case in.Author != Person:
		fail(w, http.StatusForbidden, 100, "ACCESS_DENIED", "Not enough permissions to post as "+in.Author)
		return
	case in.Visibility == "" || in.Lifecycle != "PUBLISHED" || in.Distribution == nil || in.Distribution.Feed == "":
		fail(w, http.StatusUnprocessableEntity, 0, "UNPROCESSABLE_ENTITY", "visibility, distribution and lifecycleState are required")
		return
	case utf8.RuneCountInString(in.Commentary) > 3000:
		fail(w, http.StatusUnprocessableEntity, 0, "UNPROCESSABLE_ENTITY", "commentary is longer than 3000 characters")
		return
	}
	p := &Post{Commentary: in.Commentary}
	add := func(id, alt string) bool {
		im := s.byURN[id]
		if im == nil || im.data == nil || im.owner != Person {
			fail(w, http.StatusUnprocessableEntity, 0, "UNPROCESSABLE_ENTITY", "image "+id+" is not uploaded")
			return false
		}
		p.Images, p.Alts = append(p.Images, id), append(p.Alts, alt)
		return true
	}
	if in.Content != nil {
		if in.Content.Media != nil && !add(in.Content.Media.ID, in.Content.Media.Alt) {
			return
		}
		if m := in.Content.Multi; m != nil {
			if len(m.Images) < 2 || len(m.Images) > 20 {
				fail(w, http.StatusUnprocessableEntity, 0, "UNPROCESSABLE_ENTITY", "a multiImage has 2 to 20 images")
				return
			}
			for _, im := range m.Images {
				if !add(im.ID, im.Alt) {
					return
				}
			}
		}
	}
	if p.Commentary == "" && len(p.Images) == 0 {
		fail(w, http.StatusUnprocessableEntity, 0, "UNPROCESSABLE_ENTITY", "a post needs commentary or content")
		return
	}
	s.n++
	p.URN = fmt.Sprintf("urn:li:share:7%018d", s.n)
	s.posts[p.URN] = p
	w.Header().Set("x-restli-id", p.URN)
	w.WriteHeader(http.StatusCreated)
}
