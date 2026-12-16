// Package pushtest is a stand-in push service (forge 68l-1) for tests and
// browser walks: it makes fake browsers' subscriptions, takes pushes as a
// push service does (RFC 8030), checks each one's VAPID authorization and
// TTL, decrypts it with the browser's keys and keeps it, and can end a
// subscription so its next push gets 410 Gone.
package pushtest

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SgtFlame/foundation/backend/features/notifications/push"
)

// Push is one push the service took.
type Push struct {
	Subscription string          `json:"subscription"`
	TTL          int             `json:"ttl"`
	Urgency      string          `json:"urgency,omitempty"`
	Topic        string          `json:"topic,omitempty"`
	Key          string          `json:"key"` // the VAPID public key it was signed by
	Payload      json.RawMessage `json:"payload"`
	At           time.Time       `json:"at"`
}

// Refused is a push the service refused, with why.
type Refused struct {
	Subscription string `json:"subscription"`
	Status       int    `json:"status"`
	Why          string `json:"why"`
}

type browser struct {
	priv *ecdh.PrivateKey
	auth []byte
	gone bool
}

// Service is the stand-in push service.
type Service struct {
	mu       sync.Mutex
	base     string
	browsers map[string]*browser
	pushes   []Push
	refused  []Refused
	next     int
	// Status, when set, answers every push with it (429, 500: a busy service).
	Status int
}

// New makes a service whose endpoints are under base (its own address,
// such as http://127.0.0.1:9555), served by Handler.
func New(base string) *Service {
	return &Service{base: strings.TrimRight(base, "/"), browsers: map[string]*browser{}}
}

// Start serves a new service on a test server; close it when done.
func Start() (*Service, *httptest.Server) {
	s := New("")
	srv := httptest.NewServer(s.Handler())
	s.base = srv.URL
	return s, srv
}

// Subscribe makes a fake browser and gives its subscription, as
// PushSubscription.toJSON() does.
func (s *Service) Subscribe() push.Subscription {
	priv, _ := ecdh.P256().GenerateKey(rand.Reader)
	auth := make([]byte, 16)
	_, _ = rand.Read(auth)
	s.mu.Lock()
	s.next++
	id := "b" + strconv.Itoa(s.next)
	s.browsers[id] = &browser{priv: priv, auth: auth}
	s.mu.Unlock()
	var sub push.Subscription
	sub.Endpoint = s.base + "/push/" + id
	sub.Keys.P256dh = base64.RawURLEncoding.EncodeToString(priv.PublicKey().Bytes())
	sub.Keys.Auth = base64.RawURLEncoding.EncodeToString(auth)
	return sub
}

// End ends a subscription: its next push gets 410 Gone.
func (s *Service) End(sub push.Subscription) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if b := s.browsers[idOf(sub.Endpoint)]; b != nil {
		b.gone = true
	}
}

// Pushes are the pushes taken, oldest first; with a subscription, only its.
func (s *Service) Pushes(sub ...push.Subscription) []Push {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Push{}
	for _, p := range s.pushes {
		if len(sub) == 0 || p.Subscription == idOf(sub[0].Endpoint) {
			out = append(out, p)
		}
	}
	return out
}

// Refusals are the pushes refused.
func (s *Service) Refusals() []Refused {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Refused{}, s.refused...)
}

func idOf(endpoint string) string {
	i := strings.LastIndex(endpoint, "/")
	return endpoint[i+1:]
}

// Handler serves the push endpoints (POST /push/<id>) and, for walks,
// POST /subscribe (a new fake browser's subscription), GET /pushes[?sub=<id>]
// and POST /end/<id>.
func (s *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /push/{id}", s.take)
	mux.HandleFunc("POST /subscribe", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, s.Subscribe())
	})
	mux.HandleFunc("GET /pushes", func(w http.ResponseWriter, r *http.Request) {
		out := s.Pushes()
		if id := r.URL.Query().Get("sub"); id != "" {
			out = s.Pushes(push.Subscription{Endpoint: id})
		}
		writeJSON(w, map[string]any{"pushes": out, "refused": s.Refusals()})
	})
	mux.HandleFunc("POST /end/{id}", func(w http.ResponseWriter, r *http.Request) {
		s.End(push.Subscription{Endpoint: r.PathValue("id")})
		w.WriteHeader(http.StatusNoContent)
	})
	return mux
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Service) take(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	refuse := func(code int, why string) {
		s.mu.Lock()
		s.refused = append(s.refused, Refused{Subscription: id, Status: code, Why: why})
		s.mu.Unlock()
		http.Error(w, why, code)
	}
	s.mu.Lock()
	b := s.browsers[id]
	status := s.Status
	s.mu.Unlock()
	if b == nil || b.gone {
		refuse(http.StatusGone, "this subscription has ended")
		return
	}
	if status != 0 {
		refuse(status, "the stand-in is told to refuse")
		return
	}
	u, _ := url.Parse(s.base)
	audience := u.Scheme + "://" + u.Host
	key, err := push.VerifyAuthorization(r.Header.Get("Authorization"), audience, time.Now())
	if err != nil {
		refuse(http.StatusUnauthorized, err.Error())
		return
	}
	ttl, err := strconv.Atoi(r.Header.Get("TTL"))
	if err != nil || ttl < 0 {
		refuse(http.StatusBadRequest, "a push needs a TTL")
		return
	}
	if r.Header.Get("Content-Encoding") != "aes128gcm" {
		refuse(http.StatusUnsupportedMediaType, "a push is aes128gcm")
		return
	}
	body, _ := io.ReadAll(io.LimitReader(r.Body, 8192))
	plain, err := push.Decrypt(b.priv, b.auth, body)
	if err != nil {
		refuse(http.StatusBadRequest, "cannot decrypt: "+err.Error())
		return
	}
	p := Push{Subscription: id, TTL: ttl, Urgency: r.Header.Get("Urgency"), Topic: r.Header.Get("Topic"), Key: key, At: time.Now()}
	if json.Valid(plain) {
		p.Payload = plain
	} else {
		p.Payload, _ = json.Marshal(string(plain))
	}
	s.mu.Lock()
	s.pushes = append(s.pushes, p)
	s.mu.Unlock()
	w.WriteHeader(http.StatusCreated)
}
