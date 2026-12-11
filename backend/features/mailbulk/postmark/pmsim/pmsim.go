// Package pmsim is a stand-in for Postmark's API (forge 62c-2), written
// from Postmark's API reference, so mail.postmark is tested without an
// account: an HTTP server that checks the server and account tokens,
// keeps the account's domains, the server's webhooks and the messages
// sent, answers /email/batch as Postmark does (an entry per message,
// ErrorCode 0 when accepted), and raises each message's webhook records
// with the headers of the webhook that would carry them.
//
// Addresses act as Postmark's test addresses suggest: a local part
// holding "bounce" bounces hard, "complaint" is delivered then marked as
// spam, "inactive" is refused with 406 (suppressed); any other is
// delivered.
package pmsim

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/mail"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SgtFlame/foundation/backend/features/mailbulk/postmark"
)

// Simulator is one Postmark account with one server.
type Simulator struct {
	ServerToken, AccountToken string
	// HookSecret is the secret Settings gives, carried by records when no
	// webhook was registered (as if one had been with it).
	HookSecret string
	Server     *httptest.Server

	mu       sync.Mutex
	domains  map[string]*postmark.Domain
	messages []*Message
	webhooks map[int64]*postmark.Webhook
	records  map[string][]Delivery // message id → its records, in order
	throttle bool
	n        int64
}

// Message is one sent message, as Postmark received it.
type Message struct {
	postmark.Message
	ID string
}

// Delivery is one webhook post: its headers and body.
type Delivery struct {
	Header http.Header
	Body   []byte
}

// New starts a simulator; Close stops it.
func New() *Simulator {
	s := &Simulator{ServerToken: "server-token", AccountToken: "account-token", HookSecret: "hook-secret",
		domains: map[string]*postmark.Domain{}, webhooks: map[int64]*postmark.Webhook{}, records: map[string][]Delivery{}}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	return s
}

// Close stops the server.
func (s *Simulator) Close() { s.Server.Close() }

// Options point mail.postmark at the simulator.
func (s *Simulator) Options() postmark.Options {
	return postmark.Options{BaseURL: s.Server.URL, HTTP: s.Server.Client()}
}

// Settings are a connection's resolved settings with both tokens.
func (s *Simulator) Settings() string {
	raw, _ := json.Marshal(postmark.Settings{ServerToken: s.ServerToken, AccountToken: s.AccountToken, HookSecret: s.HookSecret})
	return string(raw)
}

func (s *Simulator) next() int64 { s.n++; return s.n }

// Add puts a domain in the account, its DKIM pending.
func (s *Simulator) Add(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.add(name)
}

func (s *Simulator) add(name string) *postmark.Domain {
	if d, ok := s.domains[name]; ok {
		return d
	}
	d := &postmark.Domain{ID: s.next(), Name: name, DKIMPendingHost: "20261211pm._domainkey." + name, DKIMPendingTextValue: "k=rsa;p=MIGfMA0GCSq" + strconv.Itoa(len(name)),
		ReturnPathDomain: "pm-bounces." + name, ReturnPathDomainCNAMEValue: "pm.mtasv.net"}
	s.domains[name] = d
	return d
}

// Verify adds a domain if needed and marks its DKIM and Return-Path
// verified.
func (s *Simulator) Verify(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.add(name)
	d.DKIMVerified, d.ReturnPathDomainVerified = true, true
	d.DKIMHost, d.DKIMTextValue = d.DKIMPendingHost, d.DKIMPendingTextValue
	d.DKIMPendingHost, d.DKIMPendingTextValue = "", ""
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

// Webhooks are the server's webhooks.
func (s *Simulator) Webhooks() []postmark.Webhook {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []postmark.Webhook
	for _, w := range s.webhooks {
		out = append(out, *w)
	}
	return out
}

// Records are the webhook posts a message has had so far.
func (s *Simulator) Records(messageID string) []Delivery {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Delivery(nil), s.records[messageID]...)
}

// Open records an open of a message.
func (s *Simulator) Open(messageID string) error {
	return s.raise(messageID, postmark.Record{RecordType: "Open"})
}

// Click records a click on a link of a message.
func (s *Simulator) Click(messageID, link string) error {
	return s.raise(messageID, postmark.Record{RecordType: "Click", OriginalLink: link})
}

func (s *Simulator) raise(messageID string, rec postmark.Record) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, m := range s.messages {
		if m.ID == messageID {
			rec.ReceivedAt = time.Now().UTC().Add(time.Duration(len(s.records[messageID])) * time.Second).Format(time.RFC3339)
			s.record(m, rec)
			return nil
		}
	}
	return fmt.Errorf("no message %s", messageID)
}

// trigger says whether a webhook takes a record type.
func trigger(w *postmark.Webhook, t string) bool {
	switch t {
	case "Open":
		return w.Triggers.Open.Enabled
	case "Click":
		return w.Triggers.Click.Enabled
	case "Delivery":
		return w.Triggers.Delivery.Enabled
	case "Bounce":
		return w.Triggers.Bounce.Enabled
	case "SpamComplaint":
		return w.Triggers.SpamComplaint.Enabled
	}
	return false
}

// record keeps a record for each webhook of the message's stream that
// takes it (with its headers), or one with HookSecret when there is none.
func (s *Simulator) record(m *Message, rec postmark.Record) {
	rec.MessageID, rec.MessageStream, rec.Metadata = m.ID, m.MessageStream, m.Metadata
	addr := m.To
	if a, err := mail.ParseAddress(m.To); err == nil {
		addr = a.Address
	}
	switch rec.RecordType {
	case "Bounce", "SpamComplaint":
		rec.ID, rec.Email = s.next(), addr
	default:
		rec.Recipient = addr
	}
	body, _ := json.Marshal(rec)
	var hooks []*postmark.Webhook
	for _, w := range s.webhooks {
		if w.MessageStream == m.MessageStream {
			hooks = append(hooks, w)
		}
	}
	if len(hooks) == 0 {
		h := http.Header{}
		h.Set(postmark.SecretHeader, s.HookSecret)
		s.records[m.ID] = append(s.records[m.ID], Delivery{Header: h, Body: body})
		return
	}
	for _, w := range hooks {
		if !trigger(w, rec.RecordType) {
			continue
		}
		h := http.Header{}
		for _, x := range w.HttpHeaders {
			h.Set(x.Name, x.Value)
		}
		s.records[m.ID] = append(s.records[m.ID], Delivery{Header: h, Body: body})
	}
}

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, status, code int, msg string) {
	reply(w, status, map[string]any{"ErrorCode": code, "Message": msg})
}

func (s *Simulator) serve(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.throttle {
		fail(w, 429, 429, "Rate limit exceeded")
		return
	}
	body, _ := io.ReadAll(r.Body)
	path := r.URL.Path
	if strings.HasPrefix(path, "/domains") {
		if r.Header.Get("X-Postmark-Account-Token") != s.AccountToken {
			fail(w, 401, 10, "Request does not contain a valid Account token.")
			return
		}
		s.serveDomains(w, r, path)
		return
	}
	if r.Header.Get("X-Postmark-Server-Token") != s.ServerToken {
		fail(w, 401, 10, "Request does not contain a valid Server token.")
		return
	}
	switch {
	case path == "/server" && r.Method == "GET":
		reply(w, 200, map[string]any{"ID": 1, "Name": "Ledgerly"})
	case path == "/email/batch" && r.Method == "POST":
		s.batch(w, body)
	case path == "/webhooks" && r.Method == "GET":
		stream := r.URL.Query().Get("MessageStream")
		list := []postmark.Webhook{}
		for _, h := range s.webhooks {
			if stream == "" || h.MessageStream == stream {
				list = append(list, *h)
			}
		}
		reply(w, 200, map[string]any{"Webhooks": list})
	case path == "/webhooks" && r.Method == "POST":
		var h postmark.Webhook
		if err := json.Unmarshal(body, &h); err != nil || h.Url == "" {
			fail(w, 422, 1, "Url is required")
			return
		}
		if h.MessageStream == "" {
			h.MessageStream = "outbound"
		}
		h.ID = s.next()
		h.Verify = nil
		s.webhooks[h.ID] = &h
		reply(w, 200, h)
	case strings.HasPrefix(path, "/webhooks/"):
		id, _ := strconv.ParseInt(strings.TrimPrefix(path, "/webhooks/"), 10, 64)
		h, ok := s.webhooks[id]
		if !ok {
			fail(w, 404, 1000, "The webhook was not found.")
			return
		}
		switch r.Method {
		case "GET":
			reply(w, 200, h)
		case "DELETE":
			delete(s.webhooks, id)
			reply(w, 200, map[string]any{"ErrorCode": 0, "Message": "Webhook removed."})
		case "PUT":
			var in postmark.Webhook
			_ = json.Unmarshal(body, &in)
			if in.Url != "" {
				h.Url = in.Url
			}
			if in.HttpHeaders != nil {
				h.HttpHeaders = in.HttpHeaders
			}
			h.Triggers = in.Triggers
			reply(w, 200, h)
		default:
			fail(w, 405, 0, "method not allowed")
		}
	default:
		fail(w, 404, 0, "not found")
	}
}

func (s *Simulator) serveDomains(w http.ResponseWriter, r *http.Request, path string) {
	if path == "/domains" {
		q := r.URL.Query()
		count, _ := strconv.Atoi(q.Get("count"))
		offset, _ := strconv.Atoi(q.Get("offset"))
		if count <= 0 || count > 500 {
			fail(w, 422, 1, "count must be between 1 and 500")
			return
		}
		var all []map[string]any
		for _, d := range s.domains {
			all = append(all, map[string]any{"ID": d.ID, "Name": d.Name, "DKIMVerified": d.DKIMVerified, "ReturnPathDomainVerified": d.ReturnPathDomainVerified})
		}
		page := []map[string]any{}
		for i := offset; i < len(all) && i < offset+count; i++ {
			page = append(page, all[i])
		}
		reply(w, 200, map[string]any{"TotalCount": len(all), "Domains": page})
		return
	}
	id, _ := strconv.ParseInt(strings.TrimPrefix(path, "/domains/"), 10, 64)
	for _, d := range s.domains {
		if d.ID == id {
			reply(w, 200, d)
			return
		}
	}
	fail(w, 404, 510, "Domain not found.")
}

func (s *Simulator) batch(w http.ResponseWriter, body []byte) {
	var in []postmark.Message
	if err := json.Unmarshal(body, &in); err != nil {
		fail(w, 422, 402, "Invalid JSON")
		return
	}
	if len(in) > 500 {
		fail(w, 422, 300, "Too many messages in the batch")
		return
	}
	out := []postmark.Reply{}
	for _, m := range in {
		to, err := mail.ParseAddress(m.To)
		from, ferr := mail.ParseAddress(m.From)
		switch {
		case err != nil:
			out = append(out, postmark.Reply{To: m.To, ErrorCode: 300, Message: "Invalid 'To' address: '" + m.To + "'."})
			continue
		case ferr != nil:
			out = append(out, postmark.Reply{To: m.To, ErrorCode: 300, Message: "Invalid 'From' address."})
			continue
		case m.Subject == "":
			out = append(out, postmark.Reply{To: m.To, ErrorCode: 300, Message: "Subject is required."})
			continue
		}
		dom := from.Address[strings.LastIndex(from.Address, "@")+1:]
		if d, ok := s.domains[dom]; !ok || !d.DKIMVerified {
			out = append(out, postmark.Reply{To: m.To, ErrorCode: 400, Message: "The 'From' address you supplied is not a Sender Signature on your account."})
			continue
		}
		local := strings.ToLower(to.Address[:strings.LastIndex(to.Address, "@")])
		if strings.Contains(local, "inactive") {
			out = append(out, postmark.Reply{To: m.To, ErrorCode: 406, Message: "You tried to send to recipient(s) that have been marked as inactive."})
			continue
		}
		msg := &Message{Message: m, ID: fmt.Sprintf("b7bc2f4a-e38e-4336-af7d-%012d", s.next())}
		s.messages = append(s.messages, msg)
		now := time.Now().UTC()
		out = append(out, postmark.Reply{To: m.To, SubmittedAt: now.Format(time.RFC3339), MessageID: msg.ID, Message: "OK"})
		switch {
		case strings.Contains(local, "bounce"):
			s.record(msg, postmark.Record{RecordType: "Bounce", Type: "HardBounce", BouncedAt: now.Format(time.RFC3339),
				Description: "The server was unable to deliver your message (ex: unknown user, mailbox not found).", Details: "smtp;550 5.1.1 The email account that you tried to reach does not exist."})
		case strings.Contains(local, "complaint"):
			s.record(msg, postmark.Record{RecordType: "Delivery", DeliveredAt: now.Format(time.RFC3339), Details: "Test delivery webhook details"})
			s.record(msg, postmark.Record{RecordType: "SpamComplaint", Type: "SpamComplaint", BouncedAt: now.Add(time.Minute).Format(time.RFC3339)})
		default:
			s.record(msg, postmark.Record{RecordType: "Delivery", DeliveredAt: now.Format(time.RFC3339), Details: "Test delivery webhook details"})
		}
	}
	reply(w, 200, out)
}
