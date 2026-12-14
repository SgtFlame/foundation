// Package postmark is Postmark as a mail.bulk@1 type (forge 62c-2):
// mail.postmark, on Postmark's REST API with the tenant's own server
// token, sending on a broadcast message stream (Postmark keeps marketing
// apart from transactional mail).
//
// A connection's settings are serverToken (a secret), accountToken (a
// secret, for identity.status: Postmark keeps domains on the account) and
// messageStream (broadcast when empty).
//
//   - check: GET /server.
//   - identity.status: the account's domain of that name (GET /domains,
//     then GET /domains/<id>): verified once its DKIM is, with the DKIM
//     TXT record and the Return-Path CNAME to publish; an unknown domain
//     is not verified, with no records (add it in Postmark first).
//   - send: one POST /email/batch with a message per recipient, each
//     merged, with its own headers and an axiomKey in its Metadata.
//     Postmark has no idempotency key: the batch key is the connector
//     ledger's, and a recipient key this session already sent is a
//     duplicate. A recipient Postmark answers with an error code (406,
//     inactive: suppressed after a bounce or complaint; 300, a bad
//     address) is rejected alone. The from domain is checked first when
//     the account token is set, so an unverified one is invalid.
//   - events: Postmark's webhooks (Delivery, Bounce, SpamComplaint,
//     Open, Click) on the connection's hook, registered by the type with
//     a secret header Postmark sends back with each one (Postmark does
//     not sign its webhooks).
//
// Tests run against postmark/pmsim, never api.postmarkapp.com.
package postmark

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/mailbulk"
)

// TypeID is the connector type.
const TypeID = "mail.postmark"

// Scheme names how callbacks are verified: a secret header Postmark sends
// back with every webhook, set when the type registered it.
const Scheme = "postmark"

// SecretHeader is the header that carries the hook's secret.
const SecretHeader = "X-Axiom-Hook-Secret"

// BaseURL is Postmark's API.
const BaseURL = "https://api.postmarkapp.com"

// SettingsSchema is mail.postmark's settings.
const SettingsSchema = `{"type":"object","properties":{
  "serverToken":{"type":"secret","title":"Server API token","description":"The API token of the Postmark server the mail goes through (its API Tokens tab)"},
  "accountToken":{"type":"secret","title":"Account API token","description":"An account API token, for checking a sending domain's DKIM and Return-Path records; without it identity.status cannot answer"},
  "messageStream":{"type":"string","title":"Message stream","description":"The broadcast stream marketing mail goes on; broadcast when empty"}},
  "required":["serverToken"]}`

// Type is mail.postmark.
func Type() connectors.Type {
	return connectors.Type{
		ID: TypeID, Contracts: []string{mailbulk.ContractRef}, Source: connectors.SourceBuiltin, Settings: json.RawMessage(SettingsSchema),
		Receives: Scheme,
		Meta:     connectors.Meta{Title: "Postmark", Description: "Bulk email through the tenant's own Postmark account on a broadcast message stream: implements mail.bulk@1, sending domains with their DKIM and Return-Path records, sends of up to 50 recipients with merge fields and per-recipient headers (List-Unsubscribe), and deliveries, bounces, spam complaints, opens and clicks back through Postmark's webhooks, which the connection registers itself.", Tags: []string{"email", "bulk", "postmark"}},
	}
}

// Settings are what a connection resolves to.
type Settings struct {
	ServerToken   string `json:"serverToken"`
	AccountToken  string `json:"accountToken"`
	MessageStream string `json:"messageStream"`
	HookSecret    string `json:"hookSecret"`
}

func (s Settings) stream() string {
	if s.MessageStream != "" {
		return s.MessageStream
	}
	return "broadcast"
}

// Options are for tests: BaseURL Postmark's address (BaseURL when
// empty), HTTP the client, Now the clock.
type Options struct {
	BaseURL string
	HTTP    *http.Client
	Now     func() time.Time
}

func (o Options) base() string {
	if o.BaseURL != "" {
		return strings.TrimRight(o.BaseURL, "/")
	}
	return BaseURL
}

func (o Options) now() time.Time {
	if o.Now != nil {
		return o.Now().UTC()
	}
	return time.Now().UTC()
}

func (o Options) client() *http.Client {
	if o.HTTP != nil {
		return o.HTTP
	}
	return &http.Client{Timeout: 30 * time.Second}
}

// Impl is the adapter implementation.
func Impl(o Options) adapter.Impl {
	return adapter.Impl{Type: TypeID, Open: func(ctx adapter.Context, conn adapter.Connection) (adapter.Session, error) {
		return Open(conn, o)
	}, Receive: receiver{o}, Register: registrar{o}}
}

func readSettings(conn adapter.Connection) (Settings, error) {
	var st Settings
	if len(conn.Settings) > 0 {
		if err := json.Unmarshal(conn.Settings, &st); err != nil {
			return st, connectors.Errorf(connectors.CodeInvalid, "the connection's settings are not valid: %v", err)
		}
	}
	return st, nil
}

// Open opens a connection's session.
func Open(conn adapter.Connection, o Options) (*Session, error) {
	st, err := readSettings(conn)
	if err != nil {
		return nil, err
	}
	if st.ServerToken == "" {
		return nil, connectors.Errorf(connectors.CodeAuth, "the connection needs a Postmark server token").NotRetryable()
	}
	return &Session{o: o, st: st, hc: o.client(), sent: map[string]string{}, batches: map[string]json.RawMessage{}, verified: map[string]time.Time{}}, nil
}

// Session is one connection's Postmark server.
type Session struct {
	o  Options
	st Settings
	hc *http.Client

	mu       sync.Mutex
	sent     map[string]string          // recipient key → message id
	batches  map[string]json.RawMessage // batch key → its results
	verified map[string]time.Time       // domain → when it was seen verified
}

func (x *Session) Close() error { return nil }

// apiError is Postmark's error body.
type apiError struct {
	ErrorCode int
	Message   string
}

// do sends one request with the server token (account: the account
// token) and decodes the reply into out; a reply of 300 or more is an
// error.
func (x *Session) do(ctx adapter.Context, account bool, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		raw, _ := json.Marshal(in)
		body = bytes.NewReader(raw)
	}
	r, err := http.NewRequestWithContext(ctx, method, x.o.base()+path, body)
	if err != nil {
		return connectors.Errorf(connectors.CodeInvalid, "%v", err)
	}
	r.Header.Set("Accept", "application/json")
	if in != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	if account {
		r.Header.Set("X-Postmark-Account-Token", x.st.AccountToken)
	} else {
		r.Header.Set("X-Postmark-Server-Token", x.st.ServerToken)
	}
	resp, err := x.hc.Do(r)
	if err != nil {
		return connectors.Errorf(connectors.CodeUnavailable, "Postmark cannot be reached: %v", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 300 {
		var e apiError
		_ = json.Unmarshal(raw, &e)
		if e.Message == "" {
			e.Message = http.StatusText(resp.StatusCode)
		}
		return errorOf(resp.StatusCode, e)
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return connectors.Errorf(connectors.CodeUnavailable, "Postmark's reply is not readable: %v", err)
		}
	}
	return nil
}

// errorOf maps a Postmark error to a connector error: 401 and API code 10
// (a bad token) are auth, 429 a rate limit, 404 not found, 5xx
// unavailable, the rest invalid.
func errorOf(status int, e apiError) error {
	switch {
	case status == 429:
		return connectors.Errorf(connectors.CodeRateLimited, "Postmark asks to slow down: %s", e.Message)
	case status == 401 || status == 403 || e.ErrorCode == 10:
		return connectors.Errorf(connectors.CodeAuth, "Postmark refused the token: %s", e.Message).NotRetryable()
	case status == 404:
		return connectors.Errorf(connectors.CodeNotFound, "%s", e.Message)
	case status >= 500:
		return connectors.Errorf(connectors.CodeUnavailable, "Postmark failed: %s", e.Message)
	}
	return connectors.Errorf(connectors.CodeInvalid, "Postmark refused it (%d): %s", e.ErrorCode, e.Message)
}

// Domain is a Postmark domain, as GET /domains/<id> gives it.
type Domain struct {
	ID                         int64
	Name                       string
	DKIMVerified               bool
	DKIMHost                   string `json:",omitempty"`
	DKIMTextValue              string `json:",omitempty"`
	DKIMPendingHost            string `json:",omitempty"`
	DKIMPendingTextValue       string `json:",omitempty"`
	ReturnPathDomain           string `json:",omitempty"`
	ReturnPathDomainCNAMEValue string `json:",omitempty"`
	ReturnPathDomainVerified   bool
}

func (x *Session) identity(ctx adapter.Context, domain string) (mailbulk.Identity, error) {
	out := mailbulk.Identity{Domain: domain, DKIM: "none", Records: []mailbulk.Record{}}
	if x.st.AccountToken == "" {
		return out, connectors.Errorf(connectors.CodeInvalid, "checking a domain in Postmark needs the connection's account API token")
	}
	var id int64
	for offset := 0; ; offset += 500 {
		var page struct {
			TotalCount int
			Domains    []Domain
		}
		if err := x.do(ctx, true, "GET", fmt.Sprintf("/domains?count=500&offset=%d", offset), nil, &page); err != nil {
			return out, err
		}
		for _, d := range page.Domains {
			if strings.EqualFold(d.Name, domain) {
				id = d.ID
			}
		}
		if id != 0 || len(page.Domains) < 500 || offset+500 >= page.TotalCount {
			break
		}
	}
	if id == 0 {
		return out, nil
	}
	var d Domain
	if err := x.do(ctx, true, "GET", fmt.Sprintf("/domains/%d", id), nil, &d); err != nil {
		return out, err
	}
	out.Verified = d.DKIMVerified
	host, value := d.DKIMHost, d.DKIMTextValue
	if d.DKIMPendingHost != "" {
		host, value = d.DKIMPendingHost, d.DKIMPendingTextValue
	}
	switch {
	case d.DKIMVerified:
		out.DKIM = "verified"
	case host != "":
		out.DKIM = "pending"
	}
	if host != "" {
		out.Records = append(out.Records, mailbulk.Record{Type: "TXT", Name: host, Value: value, Purpose: "dkim"})
	}
	if d.ReturnPathDomain != "" {
		v := d.ReturnPathDomainCNAMEValue
		if v == "" {
			v = "pm.mtasv.net"
		}
		out.Records = append(out.Records, mailbulk.Record{Type: "CNAME", Name: d.ReturnPathDomain, Value: v, Purpose: "mailFrom"})
	}
	return out, nil
}

// Message is one message of a /email/batch call.
type Message struct {
	From          string
	To            string
	ReplyTo       string `json:",omitempty"`
	Subject       string
	HtmlBody      string            `json:",omitempty"`
	TextBody      string            `json:",omitempty"`
	Headers       []Header          `json:",omitempty"`
	Tag           string            `json:",omitempty"`
	Metadata      map[string]string `json:",omitempty"`
	MessageStream string
	TrackOpens    bool
	TrackLinks    string
}

// Header is one message header.
type Header struct{ Name, Value string }

// Reply is one message's entry in a /email/batch reply.
type Reply struct {
	To          string
	SubmittedAt string `json:",omitempty"`
	MessageID   string `json:",omitempty"`
	ErrorCode   int
	Message     string
}

func (x *Session) Call(ctx adapter.Context, op string, args json.RawMessage) (json.RawMessage, error) {
	switch op {
	case "check":
		if err := x.do(ctx, false, "GET", "/server", nil, nil); err != nil {
			return nil, err
		}
		return json.RawMessage(`{"ok":true}`), nil
	case "identity.status":
		var in struct{ Domain string }
		_ = json.Unmarshal(args, &in)
		d := strings.ToLower(strings.TrimSpace(in.Domain))
		if d == "" || strings.ContainsAny(d, "@ /") || !strings.Contains(d, ".") {
			return nil, connectors.Errorf(connectors.CodeInvalid, "domain is a domain like news.example.com")
		}
		id, err := x.identity(ctx, d)
		if err != nil {
			return nil, err
		}
		return json.Marshal(id)
	case "send":
		var in mailbulk.Send
		if err := json.Unmarshal(args, &in); err != nil {
			return nil, connectors.Errorf(connectors.CodeInvalid, "the arguments cannot be read: %v", err)
		}
		if err := mailbulk.CheckSend(in); err != nil {
			return nil, err
		}
		x.mu.Lock()
		done, ok := x.batches[in.Key]
		x.mu.Unlock()
		if ok {
			return done, nil
		}
		out, err := x.send(ctx, in)
		if err == nil {
			x.mu.Lock()
			x.batches[in.Key] = out
			x.mu.Unlock()
		}
		return out, err
	}
	return nil, connectors.Errorf(connectors.CodeNotSupported, "mail.postmark has no operation %s", op)
}

// sendable says whether the from domain is verified, asking Postmark at
// most every ten minutes once it was; without the account token Postmark
// itself refuses a domain it does not know.
func (x *Session) sendable(ctx adapter.Context, domain string) error {
	if x.st.AccountToken == "" {
		return nil
	}
	x.mu.Lock()
	at, ok := x.verified[domain]
	x.mu.Unlock()
	if ok && x.o.now().Sub(at) < 10*time.Minute {
		return nil
	}
	id, err := x.identity(ctx, domain)
	if err != nil {
		return err
	}
	if !id.Verified {
		return connectors.Errorf(connectors.CodeInvalid, "the domain %s is not verified in Postmark: add it and publish its DKIM record first", domain)
	}
	x.mu.Lock()
	x.verified[domain] = x.o.now()
	x.mu.Unlock()
	return nil
}

// Address writes a name and an address as a mail header does.
func Address(name, addr string) string {
	if name == "" {
		return addr
	}
	return fmt.Sprintf("%q <%s>", name, addr)
}

func (x *Session) send(ctx adapter.Context, in mailbulk.Send) (json.RawMessage, error) {
	if err := x.sendable(ctx, mailbulk.DomainOf(in.From)); err != nil {
		return nil, err
	}
	results := make([]mailbulk.Result, len(in.Recipients))
	var batch []Message
	var at []int // the recipient each message is for
	for i, r := range in.Recipients {
		x.mu.Lock()
		prev, dup := x.sent[r.Key]
		x.mu.Unlock()
		switch {
		case dup:
			results[i] = mailbulk.Result{Key: r.Key, MessageID: prev, Status: mailbulk.Duplicate}
			continue
		case !mailbulk.ValidAddress(r.To):
			results[i] = mailbulk.Result{Key: r.Key, Status: mailbulk.Rejected, Reason: fmt.Sprintf("%q is not an address", r.To)}
			continue
		}
		m := Message{From: Address(in.FromName, in.From), To: Address(r.Name, r.To), ReplyTo: in.ReplyTo, Subject: mailbulk.Merge(in.Subject, r, false),
			Metadata: map[string]string{"axiomKey": r.Key}, MessageStream: x.st.stream(), TrackLinks: "None"}
		if in.Text != "" {
			m.TextBody = mailbulk.Merge(in.Text, r, false)
		}
		if in.HTML != "" {
			m.HtmlBody = mailbulk.Merge(in.HTML, r, true)
		}
		for k, v := range r.Headers {
			m.Headers = append(m.Headers, Header{k, v})
		}
		if len(in.Tags) > 0 {
			m.Tag = in.Tags[0]
			if len(m.Tag) > 1000 {
				m.Tag = m.Tag[:1000]
			}
		}
		batch = append(batch, m)
		at = append(at, i)
	}
	if len(batch) > 0 {
		var replies []Reply
		if err := x.do(ctx, false, "POST", "/email/batch", batch, &replies); err != nil {
			return nil, err // nothing was sent: the job tries the batch again
		}
		for j, i := range at {
			r := in.Recipients[i]
			if j >= len(replies) {
				results[i] = mailbulk.Result{Key: r.Key, Status: mailbulk.Deferred, Reason: "Postmark gave no answer for it"}
				continue
			}
			p := replies[j]
			if p.ErrorCode != 0 {
				if p.ErrorCode == 429 {
					results[i] = mailbulk.Result{Key: r.Key, Status: mailbulk.Deferred, Reason: p.Message}
					continue
				}
				results[i] = mailbulk.Result{Key: r.Key, Status: mailbulk.Rejected, Reason: fmt.Sprintf("%s (Postmark %d)", p.Message, p.ErrorCode)}
				continue
			}
			x.mu.Lock()
			x.sent[r.Key] = p.MessageID
			x.mu.Unlock()
			results[i] = mailbulk.Result{Key: r.Key, MessageID: p.MessageID, Status: mailbulk.Accepted}
		}
	}
	return json.Marshal(struct {
		Results []mailbulk.Result `json:"results"`
	}{results})
}

func escape(s string) string { return url.PathEscape(s) }
