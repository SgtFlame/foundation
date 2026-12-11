package postmark

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/mail"
	"strconv"
	"strings"
	"time"

	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/mailbulk"
)

// Record is a Postmark webhook body: the fields of the record types the
// contract names (Delivery, Bounce, SpamComplaint, Open, Click).
type Record struct {
	RecordType    string
	ID            int64  `json:",omitempty"` // Bounce and SpamComplaint
	Type          string `json:",omitempty"` // a bounce's type, HardBounce …
	MessageID     string
	Recipient     string            `json:",omitempty"` // Delivery, Open, Click
	Email         string            `json:",omitempty"` // Bounce, SpamComplaint
	DeliveredAt   string            `json:",omitempty"`
	BouncedAt     string            `json:",omitempty"`
	ReceivedAt    string            `json:",omitempty"`
	Description   string            `json:",omitempty"`
	Details       string            `json:",omitempty"`
	OriginalLink  string            `json:",omitempty"`
	MessageStream string            `json:",omitempty"`
	Metadata      map[string]string `json:",omitempty"`
}

// Permanent says whether a bounce type means the address never takes
// mail: a hard bounce, a bad address, a blocked or unsubscribed one, a
// manual deactivation. The rest (soft bounces, delays, auto replies) are
// transient.
func Permanent(t string) bool {
	switch t {
	case "HardBounce", "BadEmailAddress", "Blocked", "Unsubscribe", "ManuallyDeactivated", "SpamNotification", "DnsError":
		return true
	}
	return false
}

type receiver struct{ o Options }

// Receive checks the secret header the type registered (constant time),
// then turns the record into one mail.bulk event; a record type the
// contract does not name (SubscriptionChange) gives none, so Postmark
// stops sending it.
func (r receiver) Receive(ctx adapter.Context, conn adapter.Connection, cb adapter.Callback) ([]adapter.Event, error) {
	st, err := readSettings(conn)
	if err != nil {
		return nil, err
	}
	got := cb.Header.Get(SecretHeader)
	if st.HookSecret == "" || subtle.ConstantTimeCompare([]byte(got), []byte(st.HookSecret)) != 1 {
		return nil, connectors.Errorf(connectors.CodeAuth, "the webhook's secret header does not match")
	}
	var rec Record
	if err := json.Unmarshal(cb.Body, &rec); err != nil || rec.RecordType == "" {
		return nil, connectors.Errorf(connectors.CodeInvalid, "the body is not a Postmark webhook record")
	}
	ev, ok := EventOf(conn.ID, rec)
	if !ok {
		return nil, nil
	}
	return []adapter.Event{ev}, nil
}

// EventOf turns a webhook record into a mail.bulk event, its id from the
// record (Postmark sends a record again with the same fields, so a repeat
// is one event); ok is false for a record type the contract does not name.
func EventOf(connection string, rec Record) (adapter.Event, bool) {
	var name, eid, at string
	p := map[string]any{"messageId": rec.MessageID}
	to := rec.Recipient
	switch rec.RecordType {
	case "Delivery":
		name, eid, at = "delivered", "d-"+rec.MessageID, rec.DeliveredAt
	case "Bounce":
		name, eid, at = "bounced", "b-"+strconv.FormatInt(rec.ID, 10), rec.BouncedAt
		to = rec.Email
		p["type"] = "transient"
		if Permanent(rec.Type) {
			p["type"] = "permanent"
		}
		reason := rec.Details
		if reason == "" {
			reason = rec.Description
		}
		p["reason"] = reason
	case "SpamComplaint":
		name, eid, at = "complained", "c-"+strconv.FormatInt(rec.ID, 10), rec.BouncedAt
		to = rec.Email
	case "Open":
		name, at = "opened", rec.ReceivedAt
		eid = "o-" + digest(rec.MessageID, rec.ReceivedAt)
	case "Click":
		name, at = "clicked", rec.ReceivedAt
		eid = "k-" + digest(rec.MessageID, rec.ReceivedAt, rec.OriginalLink)
		p["url"] = rec.OriginalLink
	default:
		return adapter.Event{}, false
	}
	when, err := time.Parse(time.RFC3339, at)
	if err != nil {
		when = time.Now().UTC()
	}
	when = when.UTC()
	p["id"] = eid
	p["to"] = bare(to)
	p["at"] = when.Format(time.RFC3339)
	raw, _ := json.Marshal(p)
	return adapter.Event{Contract: mailbulk.ContractRef, Name: name, ID: connection + "-" + token(eid), Payload: raw, At: when}, true
}

func digest(parts ...string) string {
	h := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(h[:12])
}

func bare(addr string) string {
	if a, err := mail.ParseAddress(addr); err == nil {
		return strings.ToLower(a.Address)
	}
	return strings.ToLower(strings.TrimSpace(addr))
}

// token keeps letters, digits, - and _ (an event id is one subject token).
func token(s string) string {
	var b strings.Builder
	for _, c := range s {
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' {
			b.WriteRune(c)
		}
	}
	return b.String()
}

// Webhook is a Postmark webhook, as /webhooks takes and gives it.
type Webhook struct {
	ID            int64 `json:",omitempty"`
	Url           string
	MessageStream string   `json:",omitempty"`
	HttpHeaders   []Header `json:",omitempty"`
	Triggers      Triggers
	Verify        *bool `json:",omitempty"`
}

// Triggers are a webhook's record types.
type Triggers struct {
	Open          Trigger
	Click         Trigger
	Delivery      Trigger
	Bounce        Trigger
	SpamComplaint Trigger
}

// Trigger turns one record type on or off.
type Trigger struct{ Enabled bool }

// triggersOf maps the listened subscription names (the contract's:
// Delivery, Bounce, Complaint, Open, Click) to Postmark's; none listens
// to them all.
func triggersOf(events []string) Triggers {
	if len(events) == 0 {
		return Triggers{Trigger{true}, Trigger{true}, Trigger{true}, Trigger{true}, Trigger{true}}
	}
	var t Triggers
	for _, e := range events {
		switch e {
		case "Open":
			t.Open.Enabled = true
		case "Click":
			t.Click.Enabled = true
		case "Delivery":
			t.Delivery.Enabled = true
		case "Bounce":
			t.Bounce.Enabled = true
		case "Complaint":
			t.SpamComplaint.Enabled = true
		}
	}
	return t
}

type registrar struct{ o Options }

func newSecret() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// Register makes a webhook on the connection's message stream for the
// hook, carrying a new secret in a header Postmark sends back with every
// record; one already there for the same URL (a registration lost on our
// side) is removed first, since its secret is not known here. Verify is
// off: Postmark's test posts would come before Foundation keeps the
// secret.
func (r registrar) Register(ctx adapter.Context, conn adapter.Connection, hook string, events []string) (adapter.Registration, string, error) {
	x, err := Open(conn, r.o)
	if err != nil {
		return adapter.Registration{}, "", err
	}
	var list struct{ Webhooks []Webhook }
	if err := x.do(ctx, false, "GET", "/webhooks?MessageStream="+escape(x.st.stream()), nil, &list); err != nil {
		return adapter.Registration{}, "", err
	}
	for _, w := range list.Webhooks {
		if w.Url == hook {
			if err := x.do(ctx, false, "DELETE", fmt.Sprintf("/webhooks/%d", w.ID), nil, nil); err != nil && !isNotFound(err) {
				return adapter.Registration{}, "", err
			}
		}
	}
	secret := newSecret()
	off := false
	var made Webhook
	in := Webhook{Url: hook, MessageStream: x.st.stream(), HttpHeaders: []Header{{SecretHeader, secret}}, Triggers: triggersOf(events), Verify: &off}
	if err := x.do(ctx, false, "POST", "/webhooks", in, &made); err != nil {
		return adapter.Registration{}, "", err
	}
	return adapter.Registration{ID: strconv.FormatInt(made.ID, 10)}, secret, nil
}

// Update changes the webhook's URL and record types, keeping its header.
func (r registrar) Update(ctx adapter.Context, conn adapter.Connection, reg adapter.Registration, hook string, events []string) (adapter.Registration, string, error) {
	x, err := Open(conn, r.o)
	if err != nil {
		return adapter.Registration{}, "", err
	}
	id, err := strconv.ParseInt(reg.ID, 10, 64)
	if err != nil || x.st.HookSecret == "" {
		return r.Register(ctx, conn, hook, events)
	}
	in := struct {
		Url         string
		HttpHeaders []Header
		Triggers    Triggers
	}{hook, []Header{{SecretHeader, x.st.HookSecret}}, triggersOf(events)}
	if err := x.do(ctx, false, "PUT", fmt.Sprintf("/webhooks/%d", id), in, nil); err != nil {
		if isNotFound(err) {
			return r.Register(ctx, conn, hook, events)
		}
		return adapter.Registration{}, "", err
	}
	return reg, "", nil
}

// Unregister removes the webhook; one already gone is fine.
func (r registrar) Unregister(ctx adapter.Context, conn adapter.Connection, reg adapter.Registration) error {
	x, err := Open(conn, r.o)
	if err != nil {
		return err
	}
	id, err := strconv.ParseInt(reg.ID, 10, 64)
	if err != nil {
		return nil
	}
	if err := x.do(ctx, false, "DELETE", fmt.Sprintf("/webhooks/%d", id), nil, nil); err != nil && !isNotFound(err) {
		return err
	}
	return nil
}

func isNotFound(err error) bool {
	ce := connectors.AsError(err)
	return ce != nil && ce.Code == connectors.CodeNotFound
}
