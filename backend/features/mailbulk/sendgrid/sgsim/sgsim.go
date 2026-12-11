// Package sgsim is a stand-in for SendGrid's v3 API (forge 62c-2),
// written from SendGrid's API reference, so mail.sendgrid is tested
// without an account: an HTTP server that checks the API key and its
// scopes, keeps the account's authenticated domains, its event webhooks
// (each with its own ECDSA P-256 key once signed) and the messages sent,
// answers /v3/mail/send with 202 and an X-Message-Id, applies each
// personalization's substitutions, and raises each message's events as
// signed event webhook posts.
//
// Addresses act on their local part: "bounce" bounces, "blocked" is
// blocked (a transient bounce), "complaint" is delivered then reported
// as spam, "suppressed" is dropped; any other is delivered.
package sgsim

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SgtFlame/foundation/backend/features/mailbulk/sendgrid"
)

// Simulator is one SendGrid account.
type Simulator struct {
	APIKey string
	Scopes []string
	// HookSecret is the public key Settings gives, signing posts when no
	// webhook was made (as if one had been, with this key).
	HookSecret string
	Server     *httptest.Server

	key *ecdsa.PrivateKey

	mu       sync.Mutex
	domains  map[string]*sendgrid.Domain
	messages []*Message
	webhooks map[string]*hook
	posts    map[string][]Post // message id → its posts, in order
	throttle bool
	n        int64
}

type hook struct {
	sendgrid.Webhook
	key *ecdsa.PrivateKey // set once signed
}

// Message is one sent message (one personalization), as SendGrid made it.
type Message struct {
	ID, XMessageID, From, FromName, ReplyTo, To, Name, Subject, Text, HTML string
	Place                                                                  int
	Headers, CustomArgs                                                    map[string]string
	Categories                                                             []string
	ClickTracking                                                          bool
}

// Post is one event webhook post: its headers and body.
type Post struct {
	Header http.Header
	Body   []byte
}

func newKey() *ecdsa.PrivateKey {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		panic(err)
	}
	return k
}

func publicOf(k *ecdsa.PrivateKey) string {
	der, _ := x509.MarshalPKIXPublicKey(&k.PublicKey)
	return base64.StdEncoding.EncodeToString(der)
}

// New starts a simulator; Close stops it.
func New() *Simulator {
	s := &Simulator{APIKey: "SG.test-key", Scopes: []string{"mail.send", "whitelabel.read", "user.webhooks.event.settings.create", "user.webhooks.event.settings.read", "user.webhooks.event.settings.update", "user.webhooks.event.settings.delete"},
		key: newKey(), domains: map[string]*sendgrid.Domain{}, webhooks: map[string]*hook{}, posts: map[string][]Post{}}
	s.HookSecret = publicOf(s.key)
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	return s
}

// Close stops the server.
func (s *Simulator) Close() { s.Server.Close() }

// Options point mail.sendgrid at the simulator.
func (s *Simulator) Options() sendgrid.Options {
	return sendgrid.Options{BaseURL: s.Server.URL, HTTP: s.Server.Client()}
}

// Settings are a connection's resolved settings.
func (s *Simulator) Settings() string {
	raw, _ := json.Marshal(sendgrid.Settings{APIKey: s.APIKey, HookSecret: s.HookSecret})
	return string(raw)
}

func (s *Simulator) next() int64 { s.n++; return s.n }

// Add puts a domain in the account, its records not yet valid.
func (s *Simulator) Add(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.add(name)
}

func (s *Simulator) add(name string) *sendgrid.Domain {
	if d, ok := s.domains[name]; ok {
		return d
	}
	id := s.next()
	u := "u" + strconv.FormatInt(1000+id, 10)
	d := &sendgrid.Domain{ID: id, Domain: name, DNS: map[string]sendgrid.DNSRecord{
		"mail_cname": {Type: "cname", Host: "em" + strconv.FormatInt(100+id, 10) + "." + name, Data: u + ".wl.sendgrid.net"},
		"dkim1":      {Type: "cname", Host: "s1._domainkey." + name, Data: "s1.domainkey." + u + ".wl.sendgrid.net"},
		"dkim2":      {Type: "cname", Host: "s2._domainkey." + name, Data: "s2.domainkey." + u + ".wl.sendgrid.net"},
	}}
	s.domains[name] = d
	return d
}

// Verify adds a domain if needed and marks its records valid.
func (s *Simulator) Verify(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.add(name)
	d.Valid = true
	for k, r := range d.DNS {
		r.Valid = true
		d.DNS[k] = r
	}
}

// Throttle makes every request answer 429 until turned off.
func (s *Simulator) Throttle(on bool) {
	s.mu.Lock()
	s.throttle = on
	s.mu.Unlock()
}

// Messages are the messages sent so far.
func (s *Simulator) Messages() []Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Message, len(s.messages))
	for i, m := range s.messages {
		out[i] = *m
	}
	return out
}

// Webhooks are the account's event webhooks.
func (s *Simulator) Webhooks() []sendgrid.Webhook {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []sendgrid.Webhook
	for _, h := range s.webhooks {
		out = append(out, h.Webhook)
	}
	return out
}

// Posts are the event webhook posts a message has had so far.
func (s *Simulator) Posts(messageID string) []Post {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Post(nil), s.posts[messageID]...)
}

// Open records an open of a message.
func (s *Simulator) Open(messageID string) error {
	return s.raise(messageID, sendgrid.Event{Event: "open"})
}

// Click records a click on a link of a message.
func (s *Simulator) Click(messageID, link string) error {
	return s.raise(messageID, sendgrid.Event{Event: "click", URL: link})
}

func (s *Simulator) raise(messageID string, e sendgrid.Event) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, m := range s.messages {
		if m.ID == messageID {
			s.event(m, e, time.Duration(len(s.posts[messageID]))*time.Second)
			return nil
		}
	}
	return fmt.Errorf("no message %s", messageID)
}

func wants(w sendgrid.Webhook, ev string) bool {
	switch ev {
	case "delivered":
		return w.Delivered
	case "bounce":
		return w.Bounce
	case "dropped":
		return w.Dropped
	case "spamreport":
		return w.SpamReport
	case "open":
		return w.Open
	case "click":
		return w.Click
	}
	return false
}

func sign(k *ecdsa.PrivateKey, body []byte) http.Header {
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	h := sha256.Sum256(append([]byte(ts), body...))
	sig, _ := ecdsa.SignASN1(rand.Reader, k, h[:])
	hd := http.Header{}
	hd.Set("Content-Type", "application/json")
	hd.Set(sendgrid.TimestampHeader, ts)
	hd.Set(sendgrid.SignatureHeader, base64.StdEncoding.EncodeToString(sig))
	return hd
}

// event posts one event of a message to every enabled webhook that takes
// it (signed with its key once signed, unsigned before), or signed with
// the simulator's own key when there is none.
func (s *Simulator) event(m *Message, e sendgrid.Event, after time.Duration) {
	e.Email = m.To
	e.Timestamp = time.Now().Add(after).Unix()
	e.EventID = fmt.Sprintf("sim-%s-%d", e.Event, s.next())
	e.MessageID = fmt.Sprintf("%s.recvd-sim-%d-%d.0", m.XMessageID, m.Place, s.n)
	e.AxiomKey, e.AxiomPlace = m.CustomArgs["axiomKey"], m.CustomArgs["axiomPlace"]
	body, _ := json.Marshal([]sendgrid.Event{e})
	if len(s.webhooks) == 0 {
		s.posts[m.ID] = append(s.posts[m.ID], Post{Header: sign(s.key, body), Body: body})
		return
	}
	for _, h := range s.webhooks {
		if !h.Enabled || !wants(h.Webhook, e.Event) {
			continue
		}
		hd := http.Header{"Content-Type": {"application/json"}}
		if h.key != nil {
			hd = sign(h.key, body)
		}
		s.posts[m.ID] = append(s.posts[m.ID], Post{Header: hd, Body: body})
	}
}

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if v != nil {
		_ = json.NewEncoder(w).Encode(v)
	}
}

func fail(w http.ResponseWriter, status int, field, msg string) {
	e := map[string]any{"message": msg}
	if field != "" {
		e["field"] = field
	}
	reply(w, status, map[string]any{"errors": []any{e}})
}

func (s *Simulator) serve(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.throttle {
		fail(w, 429, "", "too many requests")
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+s.APIKey {
		fail(w, 401, "", "The provided authorization grant is invalid, expired, or revoked")
		return
	}
	body, _ := io.ReadAll(r.Body)
	path := r.URL.Path
	const settings = "/v3/user/webhooks/event/settings"
	switch {
	case path == "/v3/scopes" && r.Method == "GET":
		reply(w, 200, map[string]any{"scopes": s.Scopes})
	case path == "/v3/whitelabel/domains" && r.Method == "GET":
		want := r.URL.Query().Get("domain")
		list := []sendgrid.Domain{}
		for _, d := range s.domains {
			if want == "" || d.Domain == want {
				list = append(list, *d)
			}
		}
		reply(w, 200, list)
	case path == "/v3/mail/send" && r.Method == "POST":
		s.send(w, body)
	case path == settings+"/all" && r.Method == "GET":
		list := []sendgrid.Webhook{}
		for _, h := range s.webhooks {
			list = append(list, h.Webhook)
		}
		reply(w, 200, map[string]any{"max_allowed": 5, "webhooks": list})
	case path == settings && r.Method == "POST":
		if len(s.webhooks) >= 5 {
			fail(w, 400, "", "the maximum number of event webhooks has been reached")
			return
		}
		var h sendgrid.Webhook
		if err := json.Unmarshal(body, &h); err != nil || !strings.HasPrefix(h.URL, "http") {
			fail(w, 400, "url", "a valid URL is required")
			return
		}
		h.ID = fmt.Sprintf("wh-%d", s.next())
		h.PublicKey = ""
		s.webhooks[h.ID] = &hook{Webhook: h}
		reply(w, 201, h)
	case strings.HasPrefix(path, settings+"/signed/") && r.Method == "PATCH":
		h, ok := s.webhooks[strings.TrimPrefix(path, settings+"/signed/")]
		if !ok {
			fail(w, 404, "", "webhook not found")
			return
		}
		var in struct{ Enabled bool }
		_ = json.Unmarshal(body, &in)
		if in.Enabled {
			if h.key == nil {
				h.key = newKey()
			}
			reply(w, 200, map[string]any{"id": h.ID, "public_key": publicOf(h.key)})
			return
		}
		h.key = nil
		reply(w, 200, map[string]any{"id": h.ID, "public_key": ""})
	case strings.HasPrefix(path, settings+"/"):
		h, ok := s.webhooks[strings.TrimPrefix(path, settings+"/")]
		if !ok {
			fail(w, 404, "", "webhook not found")
			return
		}
		switch r.Method {
		case "GET":
			reply(w, 200, h.Webhook)
		case "DELETE":
			delete(s.webhooks, h.ID)
			reply(w, 204, nil)
		case "PATCH":
			var in sendgrid.Webhook
			_ = json.Unmarshal(body, &in)
			in.ID = h.ID
			h.Webhook = in
			reply(w, 200, h.Webhook)
		default:
			fail(w, 405, "", "method not allowed")
		}
	default:
		fail(w, 404, "", "not found")
	}
}

func (s *Simulator) send(w http.ResponseWriter, body []byte) {
	var in sendgrid.Mail
	if err := json.Unmarshal(body, &in); err != nil {
		fail(w, 400, "", "Bad Request")
		return
	}
	switch {
	case len(in.Personalizations) == 0 || len(in.Personalizations) > sendgrid.MaxPersonalizations:
		fail(w, 400, "personalizations", "The personalizations field is required and must have at least one personalization.")
		return
	case len(in.Content) == 0:
		fail(w, 400, "content", "Unless a valid template_id is provided, the content parameter is required.")
		return
	}
	at := strings.LastIndex(in.From.Email, "@")
	if d, ok := s.domains[in.From.Email[at+1:]]; at < 0 || !ok || !d.Valid {
		fail(w, 403, "from", "The from address does not match a verified Sender Identity.")
		return
	}
	for i, p := range in.Personalizations {
		if len(p.To) != 1 || !strings.Contains(p.To[0].Email, "@") {
			fail(w, 400, fmt.Sprintf("personalizations.%d.to", i), "Does not contain a valid address.")
			return
		}
	}
	xid := fmt.Sprintf("sgsim%08dQ", s.next())
	for i, p := range in.Personalizations {
		m := &Message{ID: sendgrid.MessageID(xid, i), XMessageID: xid, Place: i, From: in.From.Email, FromName: in.From.Name, To: p.To[0].Email, Name: p.To[0].Name,
			Subject: firstOf(p.Subject, in.Subject), Headers: p.Headers, CustomArgs: p.CustomArgs, Categories: in.Categories, ClickTracking: true}
		if in.ReplyTo != nil {
			m.ReplyTo = in.ReplyTo.Email
		}
		if ct, ok := in.TrackingSettings["click_tracking"].(map[string]any); ok {
			m.ClickTracking, _ = ct["enable"].(bool)
		}
		for _, c := range in.Content {
			v := c.Value
			for tag, val := range p.Substitutions {
				v = strings.ReplaceAll(v, tag, val)
			}
			if c.Type == "text/plain" {
				m.Text = v
			} else {
				m.HTML = v
			}
		}
		s.messages = append(s.messages, m)
		local := strings.ToLower(m.To[:strings.LastIndex(m.To, "@")])
		switch {
		case strings.Contains(local, "suppressed"):
			s.event(m, sendgrid.Event{Event: "dropped", Reason: "Bounced Address"}, 0)
		case strings.Contains(local, "blocked"):
			s.event(m, sendgrid.Event{Event: "bounce", Type: "blocked", Reason: "421 4.7.0 Try again later", Status: "4.7.0"}, 0)
		case strings.Contains(local, "bounce"):
			s.event(m, sendgrid.Event{Event: "bounce", Type: "bounce", Reason: "550 5.1.1 The email account that you tried to reach does not exist.", Status: "5.1.1"}, 0)
		case strings.Contains(local, "complaint"):
			s.event(m, sendgrid.Event{Event: "delivered", Response: "250 OK"}, 0)
			s.event(m, sendgrid.Event{Event: "spamreport"}, time.Minute)
		default:
			s.event(m, sendgrid.Event{Event: "delivered", Response: "250 OK"}, 0)
		}
	}
	w.Header().Set("X-Message-Id", xid)
	w.WriteHeader(202)
}

func firstOf(s ...string) string {
	for _, v := range s {
		if v != "" {
			return v
		}
	}
	return ""
}
