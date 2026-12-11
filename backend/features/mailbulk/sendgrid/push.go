package sendgrid

import (
	"crypto/ecdsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/mailbulk"
)

// Event is one event of a SendGrid event webhook post (custom args come
// as fields of their own, so axiomKey and axiomPlace are read here).
type Event struct {
	Email      string `json:"email"`
	Timestamp  int64  `json:"timestamp"`
	Event      string `json:"event"`
	EventID    string `json:"sg_event_id"`
	MessageID  string `json:"sg_message_id"`
	URL        string `json:"url,omitempty"`
	Reason     string `json:"reason,omitempty"`
	Response   string `json:"response,omitempty"`
	Type       string `json:"type,omitempty"` // a bounce's: bounce or blocked
	Status     string `json:"status,omitempty"`
	AxiomKey   string `json:"axiomKey,omitempty"`
	AxiomPlace string `json:"axiomPlace,omitempty"`
	Category   any    `json:"category,omitempty"`
}

type receiver struct{ o Options }

// PublicKey reads a webhook's public key (base64 DER, as SendGrid gives
// it).
func PublicKey(b64 string) (*ecdsa.PublicKey, error) {
	der, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
	if err != nil {
		return nil, err
	}
	k, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		return nil, err
	}
	pk, ok := k.(*ecdsa.PublicKey)
	if !ok {
		return nil, fmt.Errorf("not an ECDSA key")
	}
	return pk, nil
}

// Verify checks a post's signature: ECDSA over SHA-256 of the timestamp
// header followed by the raw body, with the webhook's public key. The
// timestamp is not held to a window: SendGrid retries a post for hours,
// and events are idempotent by their ids.
func Verify(publicKey string, header map[string][]string, body []byte) error {
	get := func(k string) string {
		for name, v := range header {
			if strings.EqualFold(name, k) && len(v) > 0 {
				return v[0]
			}
		}
		return ""
	}
	sig, ts := get(SignatureHeader), get(TimestampHeader)
	if publicKey == "" || sig == "" || ts == "" {
		return connectors.Errorf(connectors.CodeAuth, "the event webhook post is not signed")
	}
	pk, err := PublicKey(publicKey)
	if err != nil {
		return connectors.Errorf(connectors.CodeAuth, "the webhook's public key cannot be read: %v", err)
	}
	der, err := base64.StdEncoding.DecodeString(sig)
	if err != nil {
		return connectors.Errorf(connectors.CodeAuth, "the signature is not base64")
	}
	h := sha256.Sum256(append([]byte(ts), body...))
	if !ecdsa.VerifyASN1(pk, h[:], der) {
		return connectors.Errorf(connectors.CodeAuth, "the event webhook's signature does not match")
	}
	return nil
}

// Receive verifies the signature with the public key kept as the hook's
// secret, then turns each event the contract names into a mail.bulk
// event.
func (r receiver) Receive(ctx adapter.Context, conn adapter.Connection, cb adapter.Callback) ([]adapter.Event, error) {
	st, err := readSettings(conn)
	if err != nil {
		return nil, err
	}
	if err := Verify(st.HookSecret, cb.Header, cb.Body); err != nil {
		return nil, err
	}
	var evs []Event
	if err := json.Unmarshal(cb.Body, &evs); err != nil {
		return nil, connectors.Errorf(connectors.CodeInvalid, "the body is not a SendGrid event list")
	}
	var out []adapter.Event
	for _, e := range evs {
		if ev, ok := EventOf(conn.ID, e); ok {
			out = append(out, ev)
		}
	}
	return out, nil
}

// MessageIDOf gives the message id send gave a recipient: the
// X-Message-Id (sg_message_id up to its first dot) and the place.
func MessageIDOf(e Event) string {
	xid, _, _ := strings.Cut(e.MessageID, ".")
	if e.AxiomPlace == "" {
		return xid
	}
	return xid + "-" + e.AxiomPlace
}

// EventOf turns a SendGrid event into a mail.bulk event, its id from
// sg_event_id; ok is false for an event the contract does not name
// (processed, deferred, unsubscribes).
func EventOf(connection string, e Event) (adapter.Event, bool) {
	p := map[string]any{"messageId": MessageIDOf(e)}
	var name string
	switch e.Event {
	case "delivered":
		name = "delivered"
	case "bounce":
		name = "bounced"
		p["type"] = "permanent"
		if e.Type == "blocked" {
			p["type"] = "transient"
		}
		p["reason"] = firstOf(e.Reason, e.Response, e.Status)
	case "dropped":
		name = "bounced"
		p["type"] = "permanent"
		p["reason"] = "dropped: " + firstOf(e.Reason, "suppressed")
	case "spamreport":
		name = "complained"
	case "open":
		name = "opened"
	case "click":
		name = "clicked"
		p["url"] = e.URL
	default:
		return adapter.Event{}, false
	}
	eid := e.EventID
	if eid == "" {
		eid = e.Event + "-" + e.MessageID + "-" + strconv.FormatInt(e.Timestamp, 10)
	}
	when := time.Unix(e.Timestamp, 0).UTC()
	if e.Timestamp == 0 {
		when = time.Now().UTC()
	}
	p["id"] = eid
	p["to"] = strings.ToLower(strings.TrimSpace(e.Email))
	p["at"] = when.Format(time.RFC3339)
	raw, _ := json.Marshal(p)
	return adapter.Event{Contract: mailbulk.ContractRef, Name: name, ID: connection + "-" + token(eid), Payload: raw, At: when}, true
}

func firstOf(s ...string) string {
	for _, v := range s {
		if v != "" {
			return v
		}
	}
	return ""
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

// Webhook is an event webhook's settings, as SendGrid takes and gives
// them.
type Webhook struct {
	ID           string `json:"id,omitempty"`
	Enabled      bool   `json:"enabled"`
	URL          string `json:"url"`
	FriendlyName string `json:"friendly_name,omitempty"`
	Delivered    bool   `json:"delivered"`
	Bounce       bool   `json:"bounce"`
	Dropped      bool   `json:"dropped"`
	SpamReport   bool   `json:"spam_report"`
	Open         bool   `json:"open"`
	Click        bool   `json:"click"`
	PublicKey    string `json:"public_key,omitempty"`
}

// webhookOf sets the event kinds the listened subscription names (the
// contract's: Delivery, Bounce, Complaint, Open, Click) ask for; none
// asks for them all. A bounce subscription takes drops too.
func webhookOf(url string, events []string) Webhook {
	w := Webhook{Enabled: true, URL: url, FriendlyName: "Axiom"}
	if len(events) == 0 {
		events = []string{"Delivery", "Bounce", "Complaint", "Open", "Click"}
	}
	for _, e := range events {
		switch e {
		case "Delivery":
			w.Delivered = true
		case "Bounce":
			w.Bounce, w.Dropped = true, true
		case "Complaint":
			w.SpamReport = true
		case "Open":
			w.Open = true
		case "Click":
			w.Click = true
		}
	}
	return w
}

const settingsPath = "/v3/user/webhooks/event/settings"

type registrar struct{ o Options }

// Register makes an event webhook for the hook (one already there for
// the same URL, a registration lost on our side, is removed first), then
// turns on its signature; the public key SendGrid gives is the hook's
// secret.
func (r registrar) Register(ctx adapter.Context, conn adapter.Connection, hook string, events []string) (adapter.Registration, string, error) {
	x, err := Open(conn, r.o)
	if err != nil {
		return adapter.Registration{}, "", err
	}
	var all struct {
		Webhooks []Webhook `json:"webhooks"`
	}
	if _, err := x.do(ctx, "GET", settingsPath+"/all", nil, &all); err != nil {
		return adapter.Registration{}, "", err
	}
	for _, w := range all.Webhooks {
		if w.URL == hook && w.ID != "" {
			if _, err := x.do(ctx, "DELETE", settingsPath+"/"+escape(w.ID), nil, nil); err != nil && !isNotFound(err) {
				return adapter.Registration{}, "", err
			}
		}
	}
	var made Webhook
	if _, err := x.do(ctx, "POST", settingsPath, webhookOf(hook, events), &made); err != nil {
		return adapter.Registration{}, "", err
	}
	if made.ID == "" {
		return adapter.Registration{}, "", connectors.Errorf(connectors.CodeUnavailable, "SendGrid made the event webhook but gave no id")
	}
	var signed Webhook
	if _, err := x.do(ctx, "PATCH", settingsPath+"/signed/"+escape(made.ID), map[string]bool{"enabled": true}, &signed); err != nil {
		return adapter.Registration{}, "", err
	}
	if signed.PublicKey == "" {
		return adapter.Registration{}, "", connectors.Errorf(connectors.CodeUnavailable, "SendGrid turned on the webhook's signature but gave no public key")
	}
	return adapter.Registration{ID: made.ID}, signed.PublicKey, nil
}

// Update changes the webhook's URL and event kinds; its key stays.
func (r registrar) Update(ctx adapter.Context, conn adapter.Connection, reg adapter.Registration, hook string, events []string) (adapter.Registration, string, error) {
	x, err := Open(conn, r.o)
	if err != nil {
		return adapter.Registration{}, "", err
	}
	if reg.ID == "" || x.st.HookSecret == "" {
		return r.Register(ctx, conn, hook, events)
	}
	if _, err := x.do(ctx, "PATCH", settingsPath+"/"+escape(reg.ID), webhookOf(hook, events), nil); err != nil {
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
	if reg.ID == "" {
		return nil
	}
	if _, err := x.do(ctx, "DELETE", settingsPath+"/"+escape(reg.ID), nil, nil); err != nil && !isNotFound(err) {
		return err
	}
	return nil
}

func isNotFound(err error) bool {
	ce := connectors.AsError(err)
	return ce != nil && ce.Code == connectors.CodeNotFound
}
