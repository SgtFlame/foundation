// Package sendgrid is SendGrid as a mail.bulk@1 type (forge 62c-2):
// mail.sendgrid, on SendGrid's v3 REST API with the tenant's own API key
// (global or EU region).
//
// A connection's settings are apiKey (a secret with the Mail Send,
// Sender Authentication read and Mail Settings scopes) and region
// (global or eu).
//
//   - check: GET /v3/scopes, which must hold mail.send.
//   - identity.status: the authenticated domain of that name (GET
//     /v3/whitelabel/domains?domain=): verified once SendGrid found its
//     records valid, with the CNAMEs to publish (the mail CNAME and the
//     two DKIM ones); an unknown domain is not verified, with no records.
//   - send: one POST /v3/mail/send with a personalization per recipient,
//     each merged, with its own headers and custom args naming the key
//     and its place. SendGrid gives one X-Message-Id per request: a
//     recipient's message id is it and the recipient's place, which the
//     events give back through the same custom args. SendGrid has no
//     idempotency key: the batch key is the connector ledger's, and a
//     recipient key this session already sent is a duplicate. A bad
//     address is rejected here alone (SendGrid would refuse the whole
//     request); one SendGrid suppresses comes back as a dropped event,
//     which is a permanent bounce. The from domain is checked first, so
//     an unverified one is invalid.
//   - events: SendGrid's signed event webhook on the connection's hook,
//     made by the type, which turns on its signature and keeps the
//     public key SendGrid gives as the hook's secret; a post holds
//     several events (delivered, bounce, dropped, spamreport, open,
//     click; the rest are skipped).
//
// Tests run against sendgrid/sgsim, never api.sendgrid.com.
package sendgrid

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/mailbulk"
)

// TypeID is the connector type.
const TypeID = "mail.sendgrid"

// Scheme names how callbacks are verified: SendGrid's signed event
// webhook, ECDSA with the public key it gave the webhook.
const Scheme = "sendgrid"

// The regions' API addresses.
const (
	BaseURL   = "https://api.sendgrid.com"
	BaseURLEU = "https://api.eu.sendgrid.com"
)

// The signed event webhook's headers.
const (
	SignatureHeader = "X-Twilio-Email-Event-Webhook-Signature"
	TimestampHeader = "X-Twilio-Email-Event-Webhook-Timestamp"
)

// MaxPersonalizations is how many recipients one mail/send takes.
const MaxPersonalizations = 1000

// SettingsSchema is mail.sendgrid's settings.
const SettingsSchema = `{"type":"object","properties":{
  "apiKey":{"type":"secret","title":"API key","description":"A SendGrid API key with Mail Send, Sender Authentication (read) and Mail Settings access"},
  "region":{"type":"string","title":"Region","description":"Where the SendGrid account lives: global, or eu for an EU regional subuser","enum":["global","eu"]}},
  "required":["apiKey"]}`

// Type is mail.sendgrid.
func Type() connectors.Type {
	return connectors.Type{
		ID: TypeID, Contracts: []string{mailbulk.ContractRef}, Source: connectors.SourceBuiltin, Settings: json.RawMessage(SettingsSchema),
		Receives: Scheme,
		Meta:     connectors.Meta{Title: "SendGrid", Description: "Bulk email through the tenant's own SendGrid account: implements mail.bulk@1, authenticated domains with their CNAME records, sends of up to 50 recipients with merge fields and per-recipient headers (List-Unsubscribe), and deliveries, bounces, drops, spam reports, opens and clicks back through SendGrid's signed event webhook, which the connection makes itself.", Tags: []string{"email", "bulk", "sendgrid"}},
	}
}

// Settings are what a connection resolves to; HookSecret is the event
// webhook's public key (base64 DER), kept as the hook's secret.
type Settings struct {
	APIKey     string `json:"apiKey"`
	Region     string `json:"region"`
	HookSecret string `json:"hookSecret"`
}

// Options are for tests: BaseURL SendGrid's address (by region when
// empty), HTTP the client, Now the clock.
type Options struct {
	BaseURL string
	HTTP    *http.Client
	Now     func() time.Time
}

func (o Options) base(st Settings) string {
	if o.BaseURL != "" {
		return strings.TrimRight(o.BaseURL, "/")
	}
	if st.Region == "eu" {
		return BaseURLEU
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
	if st.APIKey == "" {
		return nil, connectors.Errorf(connectors.CodeAuth, "the connection needs a SendGrid API key").NotRetryable()
	}
	return &Session{o: o, st: st, hc: o.client(), sent: map[string]string{}, batches: map[string]json.RawMessage{}, verified: map[string]time.Time{}}, nil
}

// Session is one connection's SendGrid account.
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

// apiError is SendGrid's error body.
type apiError struct {
	Errors []struct {
		Message string `json:"message"`
		Field   string `json:"field,omitempty"`
	} `json:"errors"`
}

func (e apiError) text(status int) string {
	var parts []string
	for _, m := range e.Errors {
		if m.Field != "" {
			parts = append(parts, m.Field+": "+m.Message)
		} else {
			parts = append(parts, m.Message)
		}
	}
	if len(parts) == 0 {
		return http.StatusText(status)
	}
	return strings.Join(parts, "; ")
}

// do sends one request and decodes the reply into out; it gives the
// reply's headers.
func (x *Session) do(ctx adapter.Context, method, path string, in, out any) (http.Header, error) {
	var body io.Reader
	if in != nil {
		raw, _ := json.Marshal(in)
		body = bytes.NewReader(raw)
	}
	r, err := http.NewRequestWithContext(ctx, method, x.o.base(x.st)+path, body)
	if err != nil {
		return nil, connectors.Errorf(connectors.CodeInvalid, "%v", err)
	}
	r.Header.Set("Authorization", "Bearer "+x.st.APIKey)
	r.Header.Set("Accept", "application/json")
	if in != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	resp, err := x.hc.Do(r)
	if err != nil {
		return nil, connectors.Errorf(connectors.CodeUnavailable, "SendGrid cannot be reached: %v", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 300 {
		var e apiError
		_ = json.Unmarshal(raw, &e)
		return resp.Header, errorOf(resp.StatusCode, e.text(resp.StatusCode))
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return resp.Header, connectors.Errorf(connectors.CodeUnavailable, "SendGrid's reply is not readable: %v", err)
		}
	}
	return resp.Header, nil
}

// errorOf maps a SendGrid error status to a connector error.
func errorOf(status int, msg string) error {
	switch {
	case status == 429:
		return connectors.Errorf(connectors.CodeRateLimited, "SendGrid asks to slow down: %s", msg)
	case status == 401 || status == 403:
		return connectors.Errorf(connectors.CodeAuth, "SendGrid refused the API key: %s", msg).NotRetryable()
	case status == 404:
		return connectors.Errorf(connectors.CodeNotFound, "%s", msg)
	case status >= 500:
		return connectors.Errorf(connectors.CodeUnavailable, "SendGrid failed: %s", msg)
	}
	return connectors.Errorf(connectors.CodeInvalid, "SendGrid refused it (%d): %s", status, msg)
}

// DNSRecord is one record of an authenticated domain.
type DNSRecord struct {
	Valid bool   `json:"valid"`
	Type  string `json:"type"`
	Host  string `json:"host"`
	Data  string `json:"data"`
}

// Domain is an authenticated domain, as /v3/whitelabel/domains gives it.
type Domain struct {
	ID     int64                `json:"id"`
	Domain string               `json:"domain"`
	Valid  bool                 `json:"valid"`
	DNS    map[string]DNSRecord `json:"dns"`
}

func (x *Session) identity(ctx adapter.Context, domain string) (mailbulk.Identity, error) {
	out := mailbulk.Identity{Domain: domain, DKIM: "none", Records: []mailbulk.Record{}}
	var list []Domain
	if _, err := x.do(ctx, "GET", "/v3/whitelabel/domains?domain="+url.QueryEscape(domain)+"&limit=50", nil, &list); err != nil {
		return out, err
	}
	var d *Domain
	for i := range list {
		if strings.EqualFold(list[i].Domain, domain) {
			d = &list[i]
			if d.Valid {
				break
			}
		}
	}
	if d == nil {
		return out, nil
	}
	out.Verified = d.Valid
	out.DKIM = "pending"
	if d.Valid {
		out.DKIM = "verified"
	}
	for _, k := range []string{"mail_cname", "dkim1", "dkim2", "mail_server", "subdomain_spf", "dkim"} {
		r, ok := d.DNS[k]
		if !ok || r.Host == "" {
			continue
		}
		purpose := "dkim"
		switch k {
		case "mail_cname", "mail_server":
			purpose = "mailFrom"
		case "subdomain_spf":
			purpose = "spf"
		}
		out.Records = append(out.Records, mailbulk.Record{Type: strings.ToUpper(r.Type), Name: r.Host, Value: r.Data, Purpose: purpose})
	}
	return out, nil
}

// Address is a mail/send address.
type Address struct {
	Email string `json:"email"`
	Name  string `json:"name,omitempty"`
}

// Personalization is one recipient of a mail/send.
type Personalization struct {
	To         []Address         `json:"to"`
	Subject    string            `json:"subject"`
	Headers    map[string]string `json:"headers,omitempty"`
	CustomArgs map[string]string `json:"custom_args"`
	// Substitutions fill the bodies' tags for this recipient.
	Substitutions map[string]string `json:"substitutions,omitempty"`
}

// Content is one body of a mail/send.
type Content struct {
	Type  string `json:"type"`
	Value string `json:"value"`
}

// Mail is a mail/send request.
type Mail struct {
	Personalizations []Personalization `json:"personalizations"`
	From             Address           `json:"from"`
	ReplyTo          *Address          `json:"reply_to,omitempty"`
	Subject          string            `json:"subject"`
	Content          []Content         `json:"content"`
	Categories       []string          `json:"categories,omitempty"`
	TrackingSettings map[string]any    `json:"tracking_settings,omitempty"`
}

func (x *Session) Call(ctx adapter.Context, op string, args json.RawMessage) (json.RawMessage, error) {
	switch op {
	case "check":
		var sc struct {
			Scopes []string `json:"scopes"`
		}
		if _, err := x.do(ctx, "GET", "/v3/scopes", nil, &sc); err != nil {
			return nil, err
		}
		for _, s := range sc.Scopes {
			if s == "mail.send" {
				return json.RawMessage(`{"ok":true}`), nil
			}
		}
		return nil, connectors.Errorf(connectors.CodeAuth, "the SendGrid API key may not send mail (it lacks the mail.send scope)").NotRetryable()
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
	return nil, connectors.Errorf(connectors.CodeNotSupported, "mail.sendgrid has no operation %s", op)
}

// sendable says whether the from domain is verified, asking SendGrid at
// most every ten minutes once it was.
func (x *Session) sendable(ctx adapter.Context, domain string) error {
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
		return connectors.Errorf(connectors.CodeInvalid, "the domain %s is not authenticated in SendGrid: add it and publish its CNAME records first", domain)
	}
	x.mu.Lock()
	x.verified[domain] = x.o.now()
	x.mu.Unlock()
	return nil
}

// MessageID is a recipient's message id: the request's X-Message-Id and
// the recipient's place in it.
func MessageID(xid string, place int) string { return xid + "-" + strconv.Itoa(place) }

func (x *Session) send(ctx adapter.Context, in mailbulk.Send) (json.RawMessage, error) {
	if err := x.sendable(ctx, mailbulk.DomainOf(in.From)); err != nil {
		return nil, err
	}
	results := make([]mailbulk.Result, len(in.Recipients))
	m := Mail{From: Address{in.From, in.FromName}, Subject: in.Subject,
		TrackingSettings: map[string]any{"click_tracking": map[string]bool{"enable": false, "enable_text": false}}}
	if in.ReplyTo != "" {
		m.ReplyTo = &Address{Email: in.ReplyTo}
	}
	// One request for the batch: the bodies' merge fields become
	// SendGrid substitution tags, which each personalization fills with
	// its recipient's values (merged as mailbulk.Merge merges them, HTML
	// escaped in the HTML body).
	text, html, fields := tagged(in.Text, "t"), tagged(in.HTML, "h"), map[string]string{}
	for k, v := range tagsOf(in.Text, "t") {
		fields[k] = v
	}
	for k, v := range tagsOf(in.HTML, "h") {
		fields[k] = v
	}
	if text != "" {
		m.Content = append(m.Content, Content{"text/plain", text})
	}
	if html != "" {
		m.Content = append(m.Content, Content{"text/html", html})
	}
	for _, t := range in.Tags {
		if len(m.Categories) == 10 {
			break
		}
		if len(t) > 255 {
			t = t[:255]
		}
		m.Categories = append(m.Categories, t)
	}
	var at []int // the recipient each personalization is for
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
		p := Personalization{To: []Address{{r.To, r.Name}}, Subject: mailbulk.Merge(in.Subject, r, false), Headers: r.Headers,
			CustomArgs: map[string]string{"axiomKey": r.Key, "axiomPlace": strconv.Itoa(len(at))}}
		if len(fields) > 0 {
			p.Substitutions = map[string]string{}
			for tag, placeholder := range fields {
				p.Substitutions[tag] = mailbulk.Merge(placeholder, r, strings.HasPrefix(tag, "-axh"))
			}
		}
		m.Personalizations = append(m.Personalizations, p)
		at = append(at, i)
	}
	if len(at) > 0 {
		h, err := x.do(ctx, "POST", "/v3/mail/send", m, nil)
		if err != nil {
			return nil, err // nothing was sent: the job tries the batch again
		}
		xid := h.Get("X-Message-Id")
		for place, i := range at {
			r := in.Recipients[i]
			id := MessageID(xid, place)
			x.mu.Lock()
			x.sent[r.Key] = id
			x.mu.Unlock()
			results[i] = mailbulk.Result{Key: r.Key, MessageID: id, Status: mailbulk.Accepted}
		}
	}
	return json.Marshal(struct {
		Results []mailbulk.Result `json:"results"`
	}{results})
}

var field = regexp.MustCompile(`\{\{\s*([A-Za-z0-9_.]+)\s*\}\}`)

// tag is the substitution tag of a merge field in a body (t text, h HTML).
func tag(kind, k string) string { return "-ax" + kind + "-" + k + "-" }

// tagged turns a body's {{field}} placeholders into substitution tags.
func tagged(s, kind string) string {
	return field.ReplaceAllStringFunc(s, func(m string) string { return tag(kind, field.FindStringSubmatch(m)[1]) })
}

// tagsOf gives a body's tags with the placeholder each stands for.
func tagsOf(s, kind string) map[string]string {
	out := map[string]string{}
	for _, m := range field.FindAllStringSubmatch(s, -1) {
		out[tag(kind, m[1])] = "{{" + m[1] + "}}"
	}
	return out
}

func escape(s string) string { return url.PathEscape(s) }
