// Package blueskysim is a pretend AT Protocol server for social.bluesky's
// tests (forge 62h-2b), written from the XRPC references of the
// operations the type uses: createSession, refreshSession, getProfile,
// getRecord, createRecord, deleteRecord, uploadBlob and getPosts. It checks
// what a real server checks (the bearer token, a TID record key, 300
// characters, four images of at most 1,000,000 bytes, blobs uploaded
// before use, facets within the text) and lets a test have people engage,
// expire tokens and fail calls.
package blueskysim

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"unicode/utf8"
)

// The account the server holds.
const (
	DID      = "did:plc:axiomtest"
	Handle   = "axiom.test"
	Password = "app-pass-word"
)

// Counts are a post's engagement.
type Counts struct{ Likes, Reposts, Replies, Quotes int }

// Post is a stored post.
type Post struct {
	URI    string
	Record map[string]any
	Counts Counts
}

type failure struct{ times, status int }

// Server is the pretend server.
type Server struct {
	mu      sync.Mutex
	posts   map[string]*Post // by rkey
	blobs   map[string]int   // cid → size
	access  map[string]bool
	refresh map[string]bool
	fails   map[string]*failure
	n       int
	// Calls counts requests by method name.
	Calls map[string]int
	// Followers is the profile's followersCount.
	Followers int
}

// New makes an empty server.
func New() *Server {
	return &Server{posts: map[string]*Post{}, blobs: map[string]int{}, access: map[string]bool{}, refresh: map[string]bool{}, fails: map[string]*failure{}, Calls: map[string]int{}}
}

// Fail makes the next times calls of a method answer status.
func (s *Server) Fail(nsid string, times, status int) {
	s.mu.Lock()
	s.fails[nsid] = &failure{times, status}
	s.mu.Unlock()
}

// ExpireTokens makes every access token given so far expired.
func (s *Server) ExpireTokens() {
	s.mu.Lock()
	s.access = map[string]bool{}
	s.mu.Unlock()
}

// Engage adds to a post's counts.
func (s *Server) Engage(uri string, c Counts) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.posts[rkeyOf(uri)]
	if p == nil {
		return false
	}
	p.Counts.Likes += c.Likes
	p.Counts.Reposts += c.Reposts
	p.Counts.Replies += c.Replies
	p.Counts.Quotes += c.Quotes
	return true
}

// Posts are the stored posts by record key.
func (s *Server) Posts() map[string]Post {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]Post{}
	for k, p := range s.posts {
		out[k] = *p
	}
	return out
}

func rkeyOf(uri string) string { return uri[strings.LastIndex(uri, "/")+1:] }

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func xerr(w http.ResponseWriter, status int, name, msg string) {
	writeJSON(w, status, map[string]string{"error": name, "message": msg})
}

var tidRe = regexp.MustCompile(`^[234567abcdefghij][234567abcdefghijklmnopqrstuvwxyz]{12}$`)

func (s *Server) token(prefix string) string {
	s.n++
	return fmt.Sprintf("%s-%d", prefix, s.n)
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	nsid := strings.TrimPrefix(r.URL.Path, "/xrpc/")
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Calls[nsid]++
	if f := s.fails[nsid]; f != nil && f.times > 0 {
		f.times--
		if f.status == http.StatusTooManyRequests {
			w.Header().Set("Retry-After", "3")
		}
		xerr(w, f.status, "Failed", "failed as asked")
		return
	}
	bearer := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	switch nsid {
	case "com.atproto.server.createSession":
		var in struct{ Identifier, Password string }
		_ = json.NewDecoder(r.Body).Decode(&in)
		if (in.Identifier != Handle && in.Identifier != DID) || in.Password != Password {
			xerr(w, http.StatusUnauthorized, "AuthenticationRequired", "Invalid identifier or password")
			return
		}
		a, rf := s.token("access"), s.token("refresh")
		s.access[a], s.refresh[rf] = true, true
		writeJSON(w, 200, map[string]any{"accessJwt": a, "refreshJwt": rf, "handle": Handle, "did": DID})
		return
	case "com.atproto.server.refreshSession":
		if !s.refresh[bearer] {
			xerr(w, http.StatusBadRequest, "ExpiredToken", "Token has expired")
			return
		}
		delete(s.refresh, bearer)
		a, rf := s.token("access"), s.token("refresh")
		s.access[a], s.refresh[rf] = true, true
		writeJSON(w, 200, map[string]any{"accessJwt": a, "refreshJwt": rf, "handle": Handle, "did": DID})
		return
	}
	if !s.access[bearer] {
		xerr(w, http.StatusBadRequest, "ExpiredToken", "Token has expired")
		return
	}
	q := r.URL.Query()
	switch nsid {
	case "app.bsky.actor.getProfile":
		writeJSON(w, 200, map[string]any{"did": DID, "handle": Handle, "displayName": "Axiom", "followersCount": s.Followers})
	case "com.atproto.repo.getRecord":
		p := s.posts[q.Get("rkey")]
		if q.Get("repo") != DID || q.Get("collection") != "app.bsky.feed.post" || p == nil {
			xerr(w, http.StatusBadRequest, "RecordNotFound", "Could not locate record")
			return
		}
		writeJSON(w, 200, map[string]any{"uri": p.URI, "cid": "cid-" + q.Get("rkey"), "value": p.Record})
	case "com.atproto.repo.uploadBlob":
		b, _ := io.ReadAll(r.Body)
		ct := r.Header.Get("Content-Type")
		if len(b) > 1_000_000 {
			xerr(w, http.StatusBadRequest, "BlobTooLarge", "This file is too large")
			return
		}
		sum := sha256.Sum256(b)
		cid := "bafk" + hex.EncodeToString(sum[:8])
		s.blobs[cid] = len(b)
		writeJSON(w, 200, map[string]any{"blob": map[string]any{"$type": "blob", "ref": map[string]string{"$link": cid}, "mimeType": ct, "size": len(b)}})
	case "com.atproto.repo.createRecord":
		var in struct {
			Repo, Collection, Rkey string
			Record                 map[string]any
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		if in.Repo != DID || in.Collection != "app.bsky.feed.post" {
			xerr(w, http.StatusBadRequest, "InvalidRequest", "wrong repo or collection")
			return
		}
		if !tidRe.MatchString(in.Rkey) {
			xerr(w, http.StatusBadRequest, "InvalidRequest", "Invalid record key: not a TID")
			return
		}
		if s.posts[in.Rkey] != nil {
			xerr(w, http.StatusBadRequest, "InvalidRequest", "Record already exists")
			return
		}
		if msg := check(in.Record, s.blobs); msg != "" {
			xerr(w, http.StatusBadRequest, "InvalidRequest", msg)
			return
		}
		uri := "at://" + DID + "/app.bsky.feed.post/" + in.Rkey
		s.posts[in.Rkey] = &Post{URI: uri, Record: in.Record}
		writeJSON(w, 200, map[string]any{"uri": uri, "cid": "cid-" + in.Rkey})
	case "com.atproto.repo.deleteRecord":
		var in struct{ Repo, Collection, Rkey string }
		_ = json.NewDecoder(r.Body).Decode(&in)
		delete(s.posts, in.Rkey)
		writeJSON(w, 200, map[string]any{})
	case "app.bsky.feed.getPosts":
		uris := q["uris"]
		if len(uris) > 25 {
			xerr(w, http.StatusBadRequest, "InvalidRequest", "too many uris")
			return
		}
		var out []any
		for _, u := range uris {
			if p := s.posts[rkeyOf(u)]; p != nil && p.URI == u {
				out = append(out, map[string]any{"uri": p.URI, "record": p.Record, "likeCount": p.Counts.Likes, "repostCount": p.Counts.Reposts, "replyCount": p.Counts.Replies, "quoteCount": p.Counts.Quotes})
			}
		}
		writeJSON(w, 200, map[string]any{"posts": out})
	default:
		xerr(w, http.StatusNotImplemented, "MethodNotImplemented", nsid)
	}
}

// check is what the server's lexicon checks of a post record.
func check(rec map[string]any, blobs map[string]int) string {
	text, _ := rec["text"].(string)
	if rec["$type"] != "app.bsky.feed.post" {
		return "record/$type must be app.bsky.feed.post"
	}
	if utf8.RuneCountInString(text) > 300 {
		return "Record/text must not be longer than 300 graphemes"
	}
	if c, _ := rec["createdAt"].(string); c == "" {
		return "Record/createdAt is required"
	}
	if fs, ok := rec["facets"].([]any); ok {
		for _, f := range fs {
			fm, _ := f.(map[string]any)
			ix, _ := fm["index"].(map[string]any)
			a, _ := ix["byteStart"].(float64)
			b, _ := ix["byteEnd"].(float64)
			if a < 0 || b > float64(len(text)) || a >= b {
				return "facet index out of range"
			}
			for _, ft := range fm["features"].([]any) {
				m := ft.(map[string]any)
				if m["$type"] == "app.bsky.richtext.facet#link" && text[int(a):int(b)] != m["uri"] {
					return "a link facet does not cover its link"
				}
				if m["$type"] == "app.bsky.richtext.facet#tag" && text[int(a):int(b)] != "#"+m["tag"].(string) {
					return "a tag facet does not cover its tag"
				}
			}
		}
	}
	if e, ok := rec["embed"].(map[string]any); ok {
		ims, _ := e["images"].([]any)
		if e["$type"] != "app.bsky.embed.images" || len(ims) > 4 {
			return "Record/embed/images must not have more than 4 elements"
		}
		for _, im := range ims {
			m := im.(map[string]any)
			blob, _ := m["image"].(map[string]any)
			ref, _ := blob["ref"].(map[string]any)
			if _, ok := blobs[fmt.Sprint(ref["$link"])]; !ok {
				return "Could not find blob"
			}
		}
	}
	return ""
}
