// Package metasim is a pretend Graph API for social.meta's tests (forge
// 66d-2), written from Meta's Graph API references for the calls the type
// makes: /me/accounts, Page photos and feed posts, a post's fields and
// insights, DELETE, Instagram media containers, their status_code,
// media_publish, and Page and Instagram account insights. It checks what
// the real API checks (the person's token for /me/accounts, the Page's
// token for the rest, unpublished photos before they are attached, an
// Instagram image_url that Facebook serves, a caption of at most 2,200
// characters, a container finished before it is published) and lets a
// test have people engage, set a day's followers, expire tokens and fail
// calls.
package metasim

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// The account the server holds.
const (
	Version   = "v21.0"
	UserToken = "user-token"
	PageToken = "page-token"
	PageID    = "1001"
	PageName  = "Harbor Bakery"
	IGID      = "17841400000000001"
	IGUser    = "harborbakery"
)

// Options shape the server: NoInstagram leaves the Page without a linked
// Instagram account; Processing makes each container report IN_PROGRESS
// once before FINISHED.
type Options struct {
	NoInstagram bool
	Processing  bool
}

// Post is a stored Page post or Instagram media.
type Post struct {
	ID, Message, Created string
	Photos               []string // attached photo ids (Facebook) or image URLs (Instagram)
	Alts                 []string
	Likes, Comments      int
	Shares               int
	Impressions, Clicks  int
	Deleted              bool
}

type photo struct {
	id, alt, url string
	attached     bool
}

type container struct {
	id, caption, imageURL, alt string
	children                   []string
	carouselItem               bool
	polls                      int
	published                  bool
}

type failure struct{ times, status, code int }

// Server is the pretend Graph API.
type Server struct {
	o          Options
	mu         sync.Mutex
	base       string
	posts      map[string]*Post
	media      map[string]*Post
	photos     map[string]*photo
	containers map[string]*container
	followers  map[string]int // day → followers (both networks)
	expired    bool
	fails      map[string]*failure
	n          int
	// Calls counts requests by "METHOD kind" (GET accounts, POST photos …).
	Calls map[string]int
}

// New makes an empty server.
func New(o Options) *Server {
	return &Server{o: o, posts: map[string]*Post{}, media: map[string]*Post{}, photos: map[string]*photo{}, containers: map[string]*container{}, followers: map[string]int{}, fails: map[string]*failure{}, Calls: map[string]int{}}
}

// SetBase sets the address the server serves photos at (the httptest
// server's URL).
func (s *Server) SetBase(base string) { s.mu.Lock(); s.base = base; s.mu.Unlock() }

// Engage adds likes, shares and comments to a post or media, and as many
// impressions as all three; false when there is none.
func (s *Server) Engage(id string, likes, shares, comments int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.posts[id]
	if p == nil {
		p = s.media[id]
	}
	if p == nil {
		return false
	}
	p.Likes += likes
	p.Shares += shares
	p.Comments += comments
	p.Impressions += likes + shares + comments
	return true
}

// SetFollowers sets the account's followers on a day (YYYY-MM-DD).
func (s *Server) SetFollowers(day string, n int) { s.mu.Lock(); s.followers[day] = n; s.mu.Unlock() }

// Expire makes every token refused (code 190) until Renew.
func (s *Server) Expire() { s.mu.Lock(); s.expired = true; s.mu.Unlock() }

// Renew accepts the tokens again.
func (s *Server) Renew() { s.mu.Lock(); s.expired = false; s.mu.Unlock() }

// Fail makes the next times calls of kind (as Calls counts them) fail
// with the HTTP status and Graph error code.
func (s *Server) Fail(kind string, times, status, code int) {
	s.mu.Lock()
	s.fails[kind] = &failure{times, status, code}
	s.mu.Unlock()
}

// Posts are the Page's posts, deleted ones included.
func (s *Server) Posts() []Post {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Post
	for _, p := range s.posts {
		out = append(out, *p)
	}
	return out
}

// Media are the Instagram account's published media.
func (s *Server) Media() []Post {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Post
	for _, p := range s.media {
		out = append(out, *p)
	}
	return out
}

func graphErr(w http.ResponseWriter, status, code, sub int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"message": msg, "type": "OAuthException", "code": code, "error_subcode": sub, "fbtrace_id": "sim"}})
}

func reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) next(prefix string) string {
	s.n++
	return fmt.Sprintf("%s%d", prefix, 100000+s.n)
}

func now() string { return time.Now().UTC().Format("2006-01-02T15:04:05-0700") }

// ServeHTTP serves the Graph API under /v21.0.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/photos/") {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("png"))
		return
	}
	path, ok := strings.CutPrefix(r.URL.Path, "/"+Version+"/")
	if !ok {
		graphErr(w, http.StatusNotFound, 803, 0, "Unknown path")
		return
	}
	if r.Method == http.MethodPost && strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") {
		if err := r.ParseMultipartForm(16 << 20); err != nil {
			graphErr(w, http.StatusBadRequest, 100, 0, "cannot read the upload")
			return
		}
	} else if err := r.ParseForm(); err != nil {
		graphErr(w, http.StatusBadRequest, 100, 0, "cannot read the form")
		return
	}
	token := r.URL.Query().Get("access_token")
	if token == "" {
		token = r.PostFormValue("access_token")
	}
	parts := strings.Split(path, "/")
	s.mu.Lock()
	defer s.mu.Unlock()
	kind := s.kindOf(r.Method, parts)
	s.Calls[kind]++
	if f := s.fails[kind]; f != nil && f.times > 0 {
		f.times--
		graphErr(w, f.status, f.code, 0, "scripted failure")
		return
	}
	if s.expired {
		graphErr(w, http.StatusBadRequest, 190, 463, "Error validating access token: Session has expired")
		return
	}
	want := PageToken
	if kind == "GET accounts" {
		want = UserToken
	}
	if token != want {
		graphErr(w, http.StatusBadRequest, 190, 0, "Invalid OAuth access token")
		return
	}
	s.serve(w, r, kind, parts)
}

func (s *Server) kindOf(method string, parts []string) string {
	switch {
	case len(parts) == 2 && parts[0] == "me" && parts[1] == "accounts":
		return method + " accounts"
	case len(parts) == 2:
		return method + " " + parts[1]
	case len(parts) == 1:
		return method + " object"
	}
	return method + " unknown"
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request, kind string, parts []string) {
	q := r.URL.Query()
	switch kind {
	case "GET accounts":
		acct := map[string]any{"id": PageID, "name": PageName, "link": "https://www.facebook.com/harborbakery", "access_token": PageToken}
		if !s.o.NoInstagram {
			acct["instagram_business_account"] = map[string]any{"id": IGID, "username": IGUser, "name": PageName}
		}
		reply(w, map[string]any{"data": []any{acct}, "paging": map[string]any{}})
	case "POST photos":
		if parts[0] != PageID {
			graphErr(w, http.StatusBadRequest, 100, 33, "Unsupported post request")
			return
		}
		if r.FormValue("published") != "false" {
			graphErr(w, http.StatusBadRequest, 100, 0, "the sim takes only unpublished photos")
			return
		}
		f, h, err := r.FormFile("source")
		if err != nil {
			graphErr(w, http.StatusBadRequest, 324, 0, "Requires upload file")
			return
		}
		data, _ := io.ReadAll(f)
		if len(data) == 0 || !strings.HasPrefix(h.Header.Get("Content-Type"), "image/") {
			graphErr(w, http.StatusBadRequest, 324, 0, "Missing or invalid image file")
			return
		}
		id := s.next("")
		s.photos[id] = &photo{id: id, alt: r.FormValue("alt_text_custom"), url: s.base + "/photos/" + id + ".png"}
		reply(w, map[string]any{"id": id})
	case "POST feed":
		if parts[0] != PageID {
			graphErr(w, http.StatusBadRequest, 100, 33, "Unsupported post request")
			return
		}
		p := &Post{ID: PageID + "_" + s.next(""), Message: r.FormValue("message"), Created: now()}
		for i := 0; ; i++ {
			v := r.FormValue(fmt.Sprintf("attached_media[%d]", i))
			if v == "" {
				break
			}
			var m struct {
				ID string `json:"media_fbid"`
			}
			_ = json.Unmarshal([]byte(v), &m)
			ph := s.photos[m.ID]
			if ph == nil || ph.attached {
				graphErr(w, http.StatusBadRequest, 100, 0, "attached_media must name unpublished photos of this Page")
				return
			}
			ph.attached = true
			p.Photos, p.Alts = append(p.Photos, ph.id), append(p.Alts, ph.alt)
		}
		if p.Message == "" && len(p.Photos) == 0 {
			graphErr(w, http.StatusBadRequest, 100, 0, "a post needs a message or attached media")
			return
		}
		s.posts[p.ID] = p
		reply(w, map[string]any{"id": p.ID})
	case "POST media":
		if parts[0] != IGID || s.o.NoInstagram {
			graphErr(w, http.StatusBadRequest, 100, 33, "Unsupported post request")
			return
		}
		c := &container{id: s.next("c"), caption: r.FormValue("caption"), imageURL: r.FormValue("image_url"), alt: r.FormValue("alt_text"), carouselItem: r.FormValue("is_carousel_item") == "true"}
		if utf8.RuneCountInString(c.caption) > 2200 {
			graphErr(w, http.StatusBadRequest, 100, 2207004, "The caption is longer than 2,200 characters")
			return
		}
		if r.FormValue("media_type") == "CAROUSEL" {
			c.children = strings.Split(r.FormValue("children"), ",")
			if len(c.children) < 2 || len(c.children) > 10 {
				graphErr(w, http.StatusBadRequest, 100, 2207005, "A carousel has 2 to 10 children")
				return
			}
			for _, ch := range c.children {
				if cc := s.containers[ch]; cc == nil || !cc.carouselItem {
					graphErr(w, http.StatusBadRequest, 100, 0, "children must be carousel item containers")
					return
				}
			}
		} else if !s.served(c.imageURL) {
			graphErr(w, http.StatusBadRequest, 9004, 2207052, "The media could not be fetched from this URI")
			return
		}
		s.containers[c.id] = c
		reply(w, map[string]any{"id": c.id})
	case "POST media_publish":
		c := s.containers[r.FormValue("creation_id")]
		if parts[0] != IGID || c == nil || c.carouselItem {
			graphErr(w, http.StatusBadRequest, 100, 0, "creation_id is not a container")
			return
		}
		if s.o.Processing && c.polls < 2 {
			graphErr(w, http.StatusBadRequest, 9007, 2207027, "Media ID is not available")
			return
		}
		if c.published {
			graphErr(w, http.StatusBadRequest, 100, 0, "the container is already published")
			return
		}
		c.published = true
		m := &Post{ID: s.next("m"), Message: c.caption, Created: now()}
		if len(c.children) == 0 {
			m.Photos, m.Alts = []string{c.imageURL}, []string{c.alt}
		}
		for _, ch := range c.children {
			cc := s.containers[ch]
			m.Photos, m.Alts = append(m.Photos, cc.imageURL), append(m.Alts, cc.alt)
		}
		s.media[m.ID] = m
		reply(w, map[string]any{"id": m.ID})
	case "GET insights":
		s.insights(w, q, parts[0])
	case "GET object":
		s.object(w, q, parts[0])
	case "DELETE object":
		p := s.posts[parts[0]]
		if p == nil || p.Deleted {
			graphErr(w, http.StatusBadRequest, 100, 33, "Object does not exist")
			return
		}
		p.Deleted = true
		reply(w, map[string]any{"success": true})
	default:
		graphErr(w, http.StatusBadRequest, 100, 0, "Unsupported request: "+kind)
	}
}

func (s *Server) served(u string) bool {
	for _, ph := range s.photos {
		if ph.url == u {
			return true
		}
	}
	return false
}

func (s *Server) object(w http.ResponseWriter, q map[string][]string, id string) {
	if ph := s.photos[id]; ph != nil {
		reply(w, map[string]any{"id": id, "images": []any{
			map[string]any{"source": ph.url + "?s=320", "width": 320, "height": 320},
			map[string]any{"source": ph.url, "width": 1080, "height": 1080},
		}})
		return
	}
	if c := s.containers[id]; c != nil {
		c.polls++
		status := "FINISHED"
		if s.o.Processing && c.polls < 2 {
			status = "IN_PROGRESS"
		}
		reply(w, map[string]any{"id": id, "status_code": status})
		return
	}
	if p := s.posts[id]; p != nil && !p.Deleted {
		reply(w, map[string]any{"id": id, "message": p.Message, "created_time": p.Created,
			"permalink_url": "https://www.facebook.com/" + strings.Replace(id, "_", "/posts/", 1),
			"reactions":     map[string]any{"data": []any{}, "summary": map[string]any{"total_count": p.Likes}},
			"comments":      map[string]any{"data": []any{}, "summary": map[string]any{"total_count": p.Comments}},
			"shares":        map[string]any{"count": p.Shares}})
		return
	}
	if m := s.media[id]; m != nil {
		reply(w, map[string]any{"id": id, "caption": m.Message, "timestamp": m.Created, "permalink": "https://www.instagram.com/p/" + id + "/", "like_count": m.Likes, "comments_count": m.Comments})
		return
	}
	graphErr(w, http.StatusBadRequest, 100, 33, "Unsupported get request. Object with ID '"+id+"' does not exist")
}

func value(name string, n int, end string) map[string]any {
	return map[string]any{"name": name, "period": "lifetime", "values": []any{map[string]any{"value": n, "end_time": end}}}
}

func (s *Server) insights(w http.ResponseWriter, q map[string][]string, id string) {
	get := func(k string) string {
		if v := q[k]; len(v) > 0 {
			return v[0]
		}
		return ""
	}
	metrics := strings.Split(get("metric"), ",")
	if p := s.posts[id]; p != nil && !p.Deleted {
		var data []any
		for _, m := range metrics {
			switch m {
			case "post_impressions":
				data = append(data, value(m, p.Impressions, ""))
			case "post_clicks":
				data = append(data, value(m, p.Clicks, ""))
			default:
				graphErr(w, http.StatusBadRequest, 100, 0, "(#100) The value must be a valid insights metric")
				return
			}
		}
		reply(w, map[string]any{"data": data})
		return
	}
	if m := s.media[id]; m != nil {
		var data []any
		for _, name := range metrics {
			switch name {
			case "views":
				data = append(data, value(name, m.Impressions, ""))
			case "shares":
				data = append(data, value(name, m.Shares, ""))
			default:
				graphErr(w, http.StatusBadRequest, 100, 0, "(#100) metric must be one of the media metrics")
				return
			}
		}
		reply(w, map[string]any{"data": data})
		return
	}
	if id != PageID && (id != IGID || s.o.NoInstagram) {
		graphErr(w, http.StatusBadRequest, 100, 33, "Object does not exist")
		return
	}
	since, err1 := time.Parse(time.DateOnly, get("since"))
	until, err2 := time.Parse(time.DateOnly, get("until"))
	if get("period") != "day" || err1 != nil || err2 != nil || !until.After(since) || until.Sub(since) > 93*24*time.Hour {
		graphErr(w, http.StatusBadRequest, 100, 0, "(#100) period day with since before until, at most 93 days apart")
		return
	}
	known := map[string]bool{"page_follows": true, "page_impressions_unique": true, "page_impressions": true, "page_post_engagements": true, "page_views_total": true}
	if id == IGID {
		known = map[string]bool{"follower_count": true, "reach": true, "profile_views": true}
	}
	var data []any
	for _, m := range metrics {
		if !known[m] {
			graphErr(w, http.StatusBadRequest, 100, 0, "(#100) The value must be a valid insights metric: "+m)
			return
		}
		var values []any
		for d := since; d.Before(until); d = d.AddDate(0, 0, 1) {
			day := d.Format(time.DateOnly)
			n, ok := s.followers[day]
			if !ok {
				continue
			}
			if m != "page_follows" && m != "follower_count" {
				n /= 10
			}
			// end_time is midnight Pacific of the next day.
			values = append(values, map[string]any{"value": n, "end_time": d.AddDate(0, 0, 1).Add(8 * time.Hour).Format("2006-01-02T15:04:05-0700")})
		}
		data = append(data, map[string]any{"name": m, "period": "day", "values": values})
	}
	reply(w, map[string]any{"data": data})
}
