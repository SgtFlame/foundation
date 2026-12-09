// Package bulktest is the Bulk mail test server (forge 62c-1a): a builtin
// connector type, bulktest.mail, implementing mail.bulk@1 over pretend
// provider accounts it keeps in memory, scripted through its own contract
// bulktest.control@1: verifying a domain, a message bouncing, being marked
// as spam, opened or clicked, and failures, so bulk sending, suppression
// and reports are built and tested without a real provider. Connections
// naming the same account share its domains, messages and suppression
// list. As at Amazon SES's mailbox simulator, mail to an address at
// bounce.test bounces and at complaint.test is marked as spam on its own.
//
// It takes the Social test server's form; its state lives in the process
// that serves the type: give it one adapter instance.
package bulktest

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/mailbulk"
)

// The test server's type and control contract.
const (
	TypeID     = "bulktest.mail"
	ControlID  = "bulktest.control"
	ControlRef = "bulktest.control@1"
)

const settings = `{"type":"object","properties":{
  "account":{"type":"string","title":"Account","description":"The pretend provider account; connections naming the same one share its domains, messages and suppression list. The connection's own when left empty"},
  "domains":{"type":"string","title":"Verified domains","description":"Domains verified from the start, separated by commas, e.g. ledgerly.test"}}}`

// Type is the test server's connector type.
func Type() connectors.Type {
	return connectors.Type{
		ID: TypeID, Contracts: []string{mailbulk.ContractRef, ControlRef}, Source: connectors.SourceBuiltin, Settings: json.RawMessage(settings),
		Meta: connectors.Meta{Title: "Bulk mail test server", Description: "A pretend bulk email provider in memory: implements mail.bulk@1 (sending domains with their DNS records, keyed sends with merge fields, delivery, bounce, complaint, open and click events) and lets tests verify a domain, bounce or complain about a message, or fail calls through bulktest.control@1. Mail to an address at bounce.test bounces and at complaint.test is marked as spam on its own. For tests and trying sends by hand; it sends no real mail.", Tags: []string{"email", "bulk", "test"}},
	}
}

// ControlContract is bulktest.control@1.
func ControlContract() connectors.Contract {
	ok := json.RawMessage(`{"type":"object","properties":{"ok":{"type":"boolean","description":"Always true"}},"required":["ok"]}`)
	msg := `{"type":"object","properties":{"messageId":{"type":"string","description":"The message's id, as send gave it"}},"required":["messageId"]}`
	return connectors.Contract{
		ID: ControlID, Version: 1,
		Meta: connectors.Meta{Title: "Bulk mail test server control", Description: "Makes the Bulk mail test server act like the outside world: a domain's DNS records found, a message bouncing, marked as spam, opened or clicked, and calls failing; and shows the account's messages with their events, its domains, its suppression list and the faults still to happen. For tests only.", Tags: []string{"email", "bulk", "test"}},
		Operations: []connectors.Operation{
			{
				ID: "verify", Title: "Verify a domain", Description: "Marks a domain verified, as if its DNS records were found; dkim failed marks its DKIM signing failed instead.",
				Effect: connectors.EffectWrite,
				Args: json.RawMessage(`{"type":"object","properties":{
  "domain":{"type":"string","description":"The domain"},
  "dkim":{"type":"string","enum":["verified","pending","failed"],"description":"Its DKIM state; verified when left out"}},"required":["domain"]}`),
				Result: json.RawMessage(mailbulk.IdentitySchema), Examples: []connectors.Example{{Args: json.RawMessage(`{"domain":"ledgerly.test"}`), Result: json.RawMessage(`{"domain":"ledgerly.test","verified":true,"dkim":"verified","records":[{"type":"CNAME","name":"bt1._domainkey.ledgerly.test","value":"bt1.dkim.bulktest.invalid","purpose":"dkim"}]}`)}},
				Errors: []string{connectors.CodeInvalid},
			},
			{
				ID: "bounce", Title: "Bounce a message", Description: "The message bounces: permanent puts its address on the account's suppression list.",
				Effect: connectors.EffectWrite,
				Args: json.RawMessage(`{"type":"object","properties":{
  "messageId":{"type":"string","description":"The message's id"},
  "type":{"type":"string","enum":["permanent","transient"],"description":"permanent when left out"},
  "reason":{"type":"string","description":"The receiving server's reason"}},"required":["messageId"]}`),
				Result: ok, Examples: []connectors.Example{{Args: json.RawMessage(`{"messageId":"m-1"}`), Result: json.RawMessage(`{"ok":true}`)}},
				Errors: []string{connectors.CodeNotFound},
			},
			{
				ID: "complain", Title: "Mark a message as spam", Description: "The recipient marks the message as spam; its address goes on the account's suppression list.",
				Effect: connectors.EffectWrite, Args: json.RawMessage(msg),
				Result: ok, Examples: []connectors.Example{{Args: json.RawMessage(`{"messageId":"m-1"}`), Result: json.RawMessage(`{"ok":true}`)}},
				Errors: []string{connectors.CodeNotFound},
			},
			{
				ID: "open", Title: "Open a message", Description: "The message's tracking image loads.",
				Effect: connectors.EffectWrite, Args: json.RawMessage(msg),
				Result: ok, Examples: []connectors.Example{{Args: json.RawMessage(`{"messageId":"m-1"}`), Result: json.RawMessage(`{"ok":true}`)}},
				Errors: []string{connectors.CodeNotFound},
			},
			{
				ID: "click", Title: "Click a link", Description: "The recipient follows a link in the message.",
				Effect: connectors.EffectWrite,
				Args: json.RawMessage(`{"type":"object","properties":{
  "messageId":{"type":"string","description":"The message's id"},
  "url":{"type":"string","description":"The link"}},"required":["messageId","url"]}`),
				Result: ok, Examples: []connectors.Example{{Args: json.RawMessage(`{"messageId":"m-1","url":"https://ledgerly.test/pricing"}`), Result: json.RawMessage(`{"ok":true}`)}},
				Errors: []string{connectors.CodeNotFound},
			},
			{
				ID: "fail", Title: "Fail the next calls", Description: "Makes the next times calls of a mail.bulk operation fail with the error kind given (rateLimited and unavailable are retried by jobs).",
				Effect: connectors.EffectWrite,
				Args: json.RawMessage(`{"type":"object","properties":{
  "operation":{"type":"string","description":"The mail.bulk operation, e.g. send"},
  "times":{"type":"integer","minimum":1,"description":"How many calls fail; once when left out"},
  "kind":{"type":"string","enum":["auth","notFound","conflict","invalid","rateLimited","unavailable","notSupported"],"description":"The error code; unavailable when left out"}},"required":["operation"]}`),
				Result: ok, Examples: []connectors.Example{{Args: json.RawMessage(`{"operation":"send","times":2,"kind":"rateLimited"}`), Result: json.RawMessage(`{"ok":true}`)}},
				Errors: []string{connectors.CodeInvalid},
			},
			{
				ID: "state", Title: "Show the state", Description: "The account's messages, newest first, each as its recipient got it with its events; its domains; its suppression list; and the faults still to happen.",
				Effect: connectors.EffectRead, Args: json.RawMessage(`{"type":"object","properties":{}}`),
				Result: json.RawMessage(`{"type":"object","properties":{
  "messages":{"type":"array","description":"The messages, newest first","items":{"type":"object","properties":{
    "messageId":{"type":"string","description":"Its id"},
    "key":{"type":"string","description":"The recipient's key"},
    "from":{"type":"string","description":"From, with the sender's name"},
    "to":{"type":"string","description":"The recipient"},
    "subject":{"type":"string","description":"The subject as sent"},
    "text":{"type":"string","description":"The text body as sent"},
    "html":{"type":"string","description":"The HTML body as sent"},
    "headers":{"type":"object","additionalProperties":{"type":"string"},"description":"Its own headers"},
    "tags":{"type":"array","items":{"type":"string"},"description":"Its tags"},
    "events":{"type":"array","items":{"type":"string"},"description":"Its events in order: delivered, bounced, complained, opened, clicked"}},"required":["messageId","key","to","subject","events"]}},
  "domains":{"type":"array","items":` + mailbulk.IdentitySchema + `,"description":"The domains asked about"},
  "suppressed":{"type":"array","items":{"type":"string"},"description":"Addresses on the account's suppression list"},
  "faults":{"type":"array","description":"Faults still to happen","items":{"type":"object","properties":{"operation":{"type":"string","description":"The operation"},"times":{"type":"integer","description":"Calls left to fail"},"kind":{"type":"string","description":"The error code"}},"required":["operation"]}}},"required":["messages","domains","suppressed","faults"]}`),
				Examples: []connectors.Example{{Args: json.RawMessage(`{}`), Result: json.RawMessage(`{"messages":[],"domains":[],"suppressed":[],"faults":[]}`)}},
			},
		},
	}
}

// Contribute registers the test server's type and control contract.
func Contribute(reg *extensions.Registry) {
	connectors.ContributeBuiltins(reg, TypeID, []connectors.Contract{ControlContract()}, []connectors.Type{Type()})
}

// Server holds every account in this process.
type Server struct {
	mu       sync.Mutex
	accounts map[string]*account
	// Now is the clock; time.Now when nil.
	Now func() time.Time
}

// New makes an empty test server.
func New() *Server { return &Server{accounts: map[string]*account{}} }

// Default is the test server the builtin adapter serves.
var Default = New()

type message struct {
	ID, Key, From, To, Subject, Text, HTML string
	Headers                                map[string]string
	Tags                                   []string
	Events                                 []string
}

type event struct {
	seq     int
	name    string
	payload json.RawMessage
}

type fault struct {
	kind  string
	times int
}

type account struct {
	domains    map[string]*mailbulk.Identity
	messages   []*message // oldest first
	keys       map[string]*message
	batches    map[string]json.RawMessage
	suppressed map[string]bool
	faults     map[string]*fault
	events     []event
	next, seq  int
	wake       chan struct{}
}

func (s *Server) account(tenant uint64, name string) *account {
	k := fmt.Sprintf("%d/%s", tenant, name)
	a := s.accounts[k]
	if a == nil {
		a = &account{domains: map[string]*mailbulk.Identity{}, keys: map[string]*message{}, batches: map[string]json.RawMessage{}, suppressed: map[string]bool{}, faults: map[string]*fault{}, wake: make(chan struct{})}
		s.accounts[k] = a
	}
	return a
}

func (s *Server) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func identity(domain string) *mailbulk.Identity {
	return &mailbulk.Identity{Domain: domain, DKIM: "pending", Records: []mailbulk.Record{
		{Type: "CNAME", Name: "bt1._domainkey." + domain, Value: "bt1.dkim.bulktest.invalid", Purpose: "dkim"},
		{Type: "CNAME", Name: "bt2._domainkey." + domain, Value: "bt2.dkim.bulktest.invalid", Purpose: "dkim"},
		{Type: "TXT", Name: "_bulktest." + domain, Value: "bulktest-verification=" + strings.ReplaceAll(domain, ".", "-"), Purpose: "verification"},
	}}
}

func (a *account) domain(d string) *mailbulk.Identity {
	d = strings.ToLower(strings.TrimSpace(d))
	id := a.domains[d]
	if id == nil {
		id = identity(d)
		a.domains[d] = id
	}
	return id
}

func (a *account) find(id string) *message {
	for _, m := range a.messages {
		if m.ID == id {
			return m
		}
	}
	return nil
}

// raise records an event on a message and wakes the watchers.
func (s *Server) raise(a *account, m *message, name string, extra map[string]any) {
	a.seq++
	p := map[string]any{"id": fmt.Sprintf("e-%d", a.seq), "messageId": m.ID, "to": m.To, "at": s.now().Format(time.RFC3339)}
	for k, v := range extra {
		p[k] = v
	}
	raw, _ := json.Marshal(p)
	a.events = append(a.events, event{seq: a.seq, name: name, payload: raw})
	m.Events = append(m.Events, name)
	if name == "complained" || (name == "bounced" && extra["type"] == "permanent") {
		a.suppressed[strings.ToLower(m.To)] = true
	}
	close(a.wake)
	a.wake = make(chan struct{})
}

// Impl is the adapter implementation of the test server's type.
func (s *Server) Impl() adapter.Impl {
	return adapter.Impl{Type: TypeID, Open: func(ctx adapter.Context, conn adapter.Connection) (adapter.Session, error) {
		var st struct{ Account, Domains string }
		_ = json.Unmarshal(conn.Settings, &st)
		if st.Account == "" {
			st.Account = conn.ID
		}
		x := &session{s: s, tenant: ctx.Tenant(), account: st.Account, conn: conn.ID}
		if st.Domains != "" {
			s.mu.Lock()
			a := s.account(x.tenant, x.account)
			for _, d := range strings.Split(st.Domains, ",") {
				if d = strings.TrimSpace(d); d != "" {
					id := a.domain(d)
					id.Verified, id.DKIM = true, "verified"
				}
			}
			s.mu.Unlock()
		}
		return x, nil
	}}
}

// Options are adapter options serving only the test server, for tests.
func (s *Server) Options(name string) adapter.Options {
	return adapter.Options{Name: name, Types: []connectors.Type{Type()}, Contracts: []connectors.Contract{mailbulk.Contract(), ControlContract()}, Impls: []adapter.Impl{s.Impl()}}
}

type session struct {
	s             *Server
	tenant        uint64
	account, conn string
}

func (x *session) Close() error { return nil }

func errf(code, format string, args ...any) error { return connectors.Errorf(code, format, args...) }

func (x *session) Call(ctx adapter.Context, op string, args json.RawMessage) (json.RawMessage, error) {
	x.s.mu.Lock()
	defer x.s.mu.Unlock()
	a := x.s.account(x.tenant, x.account)
	if ctx.Contract == ControlRef {
		return x.control(a, op, args)
	}
	if f := a.faults[op]; f != nil && f.times > 0 {
		f.times--
		if f.times == 0 {
			delete(a.faults, op)
		}
		return nil, errf(f.kind, "the test server failed %s as asked", op)
	}
	switch op {
	case "check":
		return json.RawMessage(`{"ok":true}`), nil
	case "identity.status":
		var in struct{ Domain string }
		_ = json.Unmarshal(args, &in)
		if in.Domain == "" || strings.Contains(in.Domain, "@") || !strings.Contains(in.Domain, ".") {
			return nil, errf(connectors.CodeInvalid, "domain is a domain like news.example.com")
		}
		return json.Marshal(a.domain(in.Domain))
	case "send":
		var in mailbulk.Send
		if err := json.Unmarshal(args, &in); err != nil {
			return nil, errf(connectors.CodeInvalid, "the arguments cannot be read: %v", err)
		}
		if err := mailbulk.CheckSend(in); err != nil {
			return nil, err
		}
		if prev, ok := a.batches[in.Key]; ok {
			return prev, nil
		}
		if id := a.domains[mailbulk.DomainOf(in.From)]; id == nil || !id.Verified {
			return nil, errf(connectors.CodeInvalid, "the domain %s is not verified at the provider: publish its DNS records first", mailbulk.DomainOf(in.From))
		}
		from := in.From
		if in.FromName != "" {
			from = fmt.Sprintf("%s <%s>", in.FromName, in.From)
		}
		out := struct {
			Results []mailbulk.Result `json:"results"`
		}{Results: []mailbulk.Result{}}
		for _, r := range in.Recipients {
			if m := a.keys[r.Key]; m != nil {
				out.Results = append(out.Results, mailbulk.Result{Key: r.Key, MessageID: m.ID, Status: mailbulk.Duplicate})
				continue
			}
			if !mailbulk.ValidAddress(r.To) {
				out.Results = append(out.Results, mailbulk.Result{Key: r.Key, Status: mailbulk.Rejected, Reason: fmt.Sprintf("%q is not an address", r.To)})
				continue
			}
			if a.suppressed[strings.ToLower(r.To)] {
				out.Results = append(out.Results, mailbulk.Result{Key: r.Key, Status: mailbulk.Rejected, Reason: "the address is on the provider's suppression list"})
				continue
			}
			a.next++
			m := &message{ID: fmt.Sprintf("m-%d", a.next), Key: r.Key, From: from, To: r.To, Tags: in.Tags,
				Subject: mailbulk.Merge(in.Subject, r, false), Text: mailbulk.Merge(in.Text, r, false), HTML: mailbulk.Merge(in.HTML, r, true), Headers: r.Headers}
			a.messages = append(a.messages, m)
			a.keys[r.Key] = m
			out.Results = append(out.Results, mailbulk.Result{Key: r.Key, MessageID: m.ID, Status: mailbulk.Accepted})
			switch mailbulk.DomainOf(r.To) {
			case "bounce.test":
				x.s.raise(a, m, "bounced", map[string]any{"type": "permanent", "reason": "550 5.1.1 user unknown"})
			case "complaint.test":
				x.s.raise(a, m, "delivered", nil)
				x.s.raise(a, m, "complained", nil)
			default:
				x.s.raise(a, m, "delivered", nil)
			}
		}
		raw, _ := json.Marshal(out)
		a.batches[in.Key] = raw
		return raw, nil
	}
	return nil, errf(connectors.CodeNotSupported, "the test server has no operation %s", op)
}

// Watch raises the account's events after the cursor (a sequence).
func (x *session) Watch(ctx adapter.Context, cursor json.RawMessage, emit func(adapter.Event) error) error {
	from := 0
	if len(cursor) > 0 {
		_ = json.Unmarshal(cursor, &from)
	}
	for {
		x.s.mu.Lock()
		a := x.s.account(x.tenant, x.account)
		var pending []event
		for _, e := range a.events {
			if e.seq > from {
				pending = append(pending, e)
			}
		}
		wake := a.wake
		x.s.mu.Unlock()
		for _, e := range pending {
			from = e.seq
			cur, _ := json.Marshal(e.seq)
			var p struct{ ID string }
			_ = json.Unmarshal(e.payload, &p)
			if err := emit(adapter.Event{Contract: mailbulk.ContractRef, Name: e.name, ID: x.conn + "-" + p.ID, Payload: e.payload, Cursor: cur}); err != nil {
				return err
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-wake:
		case <-time.After(50 * time.Millisecond):
		}
	}
}

func (x *session) control(a *account, op string, args json.RawMessage) (json.RawMessage, error) {
	var in struct {
		Domain, DKIM, MessageID, Type, Reason, URL, Operation, Kind string
		Times                                                       int
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return nil, errf(connectors.CodeInvalid, "the arguments cannot be read: %v", err)
	}
	ok := json.RawMessage(`{"ok":true}`)
	switch op {
	case "verify":
		if in.Domain == "" {
			return nil, errf(connectors.CodeInvalid, "verify needs a domain")
		}
		id := a.domain(in.Domain)
		id.Verified = true
		id.DKIM = "verified"
		if in.DKIM != "" {
			id.DKIM = in.DKIM
		}
		return json.Marshal(id)
	case "bounce", "complain", "open", "click":
		m := a.find(in.MessageID)
		if m == nil {
			return nil, errf(connectors.CodeNotFound, "there is no message %q", in.MessageID)
		}
		switch op {
		case "bounce":
			t := in.Type
			if t == "" {
				t = "permanent"
			}
			x.s.raise(a, m, "bounced", map[string]any{"type": t, "reason": in.Reason})
		case "complain":
			x.s.raise(a, m, "complained", nil)
		case "open":
			x.s.raise(a, m, "opened", nil)
		case "click":
			if in.URL == "" {
				return nil, errf(connectors.CodeInvalid, "click needs a url")
			}
			x.s.raise(a, m, "clicked", map[string]any{"url": in.URL})
		}
		return ok, nil
	case "fail":
		if in.Operation == "" {
			return nil, errf(connectors.CodeInvalid, "fail needs an operation")
		}
		if in.Kind == "" {
			in.Kind = connectors.CodeUnavailable
		}
		a.faults[in.Operation] = &fault{kind: in.Kind, times: max(in.Times, 1)}
		return ok, nil
	case "state":
		type f struct {
			Operation string `json:"operation"`
			Times     int    `json:"times"`
			Kind      string `json:"kind"`
		}
		type m struct {
			MessageID string            `json:"messageId"`
			Key       string            `json:"key"`
			From      string            `json:"from,omitempty"`
			To        string            `json:"to"`
			Subject   string            `json:"subject"`
			Text      string            `json:"text,omitempty"`
			HTML      string            `json:"html,omitempty"`
			Headers   map[string]string `json:"headers,omitempty"`
			Tags      []string          `json:"tags,omitempty"`
			Events    []string          `json:"events"`
		}
		out := struct {
			Messages   []m                  `json:"messages"`
			Domains    []*mailbulk.Identity `json:"domains"`
			Suppressed []string             `json:"suppressed"`
			Faults     []f                  `json:"faults"`
		}{Messages: []m{}, Domains: []*mailbulk.Identity{}, Suppressed: []string{}, Faults: []f{}}
		for i := len(a.messages) - 1; i >= 0; i-- {
			v := a.messages[i]
			out.Messages = append(out.Messages, m{MessageID: v.ID, Key: v.Key, From: v.From, To: v.To, Subject: v.Subject, Text: v.Text, HTML: v.HTML, Headers: v.Headers, Tags: v.Tags, Events: append([]string{}, v.Events...)})
		}
		for _, d := range a.domains {
			out.Domains = append(out.Domains, d)
		}
		sort.Slice(out.Domains, func(i, j int) bool { return out.Domains[i].Domain < out.Domains[j].Domain })
		for addr := range a.suppressed {
			out.Suppressed = append(out.Suppressed, addr)
		}
		sort.Strings(out.Suppressed)
		for o, ft := range a.faults {
			out.Faults = append(out.Faults, f{Operation: o, Times: ft.times, Kind: ft.kind})
		}
		sort.Slice(out.Faults, func(i, j int) bool { return out.Faults[i].Operation < out.Faults[j].Operation })
		return json.Marshal(out)
	}
	return nil, errf(connectors.CodeNotSupported, "the test server's control has no operation %s", op)
}
