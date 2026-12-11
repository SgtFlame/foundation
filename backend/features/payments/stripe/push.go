package stripe

import (
	"encoding/json"
	"net/http"
	"net/url"
	"time"

	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/connectors/hooks/verify"
	"github.com/SgtFlame/foundation/backend/features/payments"
)

// sEvent is a Stripe event.
type sEvent struct {
	ID      string `json:"id"`
	Type    string `json:"type"`
	Created int64  `json:"created"`
	Data    struct {
		Object json.RawMessage `json:"object"`
	} `json:"data"`
}

// eventOf turns a Stripe event of a type the contract names into ours;
// ok is false for any other type.
func eventOf(e sEvent) (adapter.Event, bool, error) {
	name := payments.EventName(e.Type)
	if name == "" {
		return adapter.Event{}, false, nil
	}
	obj, err := Normalize(e.Data.Object)
	if err != nil {
		return adapter.Event{}, false, connectors.Errorf(connectors.CodeInvalid, "the event's object cannot be read: %v", err)
	}
	at := time.Unix(e.Created, 0).UTC()
	raw, _ := json.Marshal(payments.Notice{ID: e.ID, Type: e.Type, At: at.Format(time.RFC3339), Object: obj})
	return adapter.Event{Contract: payments.ContractRef, Name: name, ID: e.ID, Payload: raw, At: at}, true, nil
}

type receiver struct{ o Options }

// Receive verifies a pushed event with the registered endpoint's secret,
// else the one set by hand, and turns it into ours (none for a type the
// contract does not name, which is answered 200 so Stripe stops sending).
func (r receiver) Receive(ctx adapter.Context, conn adapter.Connection, cb adapter.Callback) ([]adapter.Event, error) {
	st, err := readSettings(conn)
	if err != nil {
		return nil, err
	}
	secret := st.HookSecret
	if secret == "" {
		secret = st.WebhookSecret
	}
	now := cb.ReceivedAt
	if now.IsZero() {
		now = r.o.now()
	}
	if err := verify.Verify(verify.Stripe, secret, cb.Header, cb.Body, now); err != nil {
		// A dashboard endpoint's secret may be set beside a registered one.
		if st.WebhookSecret == "" || secret == st.WebhookSecret || verify.Verify(verify.Stripe, st.WebhookSecret, cb.Header, cb.Body, now) != nil {
			return nil, connectors.Errorf(connectors.CodeAuth, "the Stripe signature does not match: %v", err)
		}
	}
	var e sEvent
	if err := json.Unmarshal(cb.Body, &e); err != nil || e.ID == "" {
		return nil, connectors.Errorf(connectors.CodeInvalid, "the body is not a Stripe event")
	}
	ev, ok, err := eventOf(e)
	if err != nil || !ok {
		return nil, err
	}
	return []adapter.Event{ev}, nil
}

type registrar struct{ o Options }

type sEndpoint struct {
	ID     string `json:"id"`
	URL    string `json:"url"`
	Secret string `json:"secret"`
}

func (r registrar) session(conn adapter.Connection) (*Session, error) { return Open(conn, r.o) }

// enabled is Stripe's enabled_events for the listened subscription names
// (Stripe event types); none listens to every type the contract names.
func enabled(events []string) []string {
	if len(events) > 0 {
		return events
	}
	var all []string
	for _, e := range payments.Events {
		all = append(all, e.Type)
	}
	return all
}

// Register makes a webhook endpoint for the hook. Stripe gives an
// endpoint's secret only when it is made, so one already there for the
// same URL (a registration lost on our side) is deleted and made again.
func (r registrar) Register(ctx adapter.Context, conn adapter.Connection, hook string, events []string) (adapter.Registration, string, error) {
	x, err := r.session(conn)
	if err != nil {
		return adapter.Registration{}, "", err
	}
	var list struct {
		Data []sEndpoint `json:"data"`
	}
	if err := x.call(ctx, http.MethodGet, "/v1/webhook_endpoints", url.Values{"limit": {"100"}}, "", &list); err != nil {
		return adapter.Registration{}, "", err
	}
	for _, e := range list.Data {
		if e.URL == hook {
			if err := x.call(ctx, http.MethodDelete, "/v1/webhook_endpoints/"+url.PathEscape(e.ID), nil, "", nil); err != nil && !isNotFound(err) {
				return adapter.Registration{}, "", err
			}
		}
	}
	f := url.Values{"url": {hook}, "api_version": {APIVersion}, "description": {"Axiom"}, "metadata[axiom]": {"1"}}
	for _, e := range enabled(events) {
		f.Add("enabled_events[]", e)
	}
	var made sEndpoint
	if err := x.call(ctx, http.MethodPost, "/v1/webhook_endpoints", f, "", &made); err != nil {
		return adapter.Registration{}, "", err
	}
	return adapter.Registration{ID: made.ID}, made.Secret, nil
}

// Update changes the endpoint's URL and events, keeping its secret.
func (r registrar) Update(ctx adapter.Context, conn adapter.Connection, reg adapter.Registration, hook string, events []string) (adapter.Registration, string, error) {
	x, err := r.session(conn)
	if err != nil {
		return adapter.Registration{}, "", err
	}
	id, err := idPath(reg.ID)
	if err != nil {
		return r.Register(ctx, conn, hook, events)
	}
	f := url.Values{"url": {hook}}
	for _, e := range enabled(events) {
		f.Add("enabled_events[]", e)
	}
	if err := x.call(ctx, http.MethodPost, "/v1/webhook_endpoints/"+id, f, "", nil); err != nil {
		if isNotFound(err) {
			return r.Register(ctx, conn, hook, events)
		}
		return adapter.Registration{}, "", err
	}
	return reg, "", nil
}

// Unregister deletes the endpoint; one already gone is fine.
func (r registrar) Unregister(ctx adapter.Context, conn adapter.Connection, reg adapter.Registration) error {
	x, err := r.session(conn)
	if err != nil {
		return err
	}
	id, err := idPath(reg.ID)
	if err != nil {
		return nil
	}
	if err := x.call(ctx, http.MethodDelete, "/v1/webhook_endpoints/"+id, nil, "", nil); err != nil && !isNotFound(err) {
		return err
	}
	return nil
}

func isNotFound(err error) bool {
	ce := connectors.AsError(err)
	return ce != nil && ce.Code == connectors.CodeNotFound
}

// Watch polls Stripe's events newer than the cursor (the last event id
// emitted), oldest first. With no cursor it starts at the newest event,
// so a new connection reports what happens from now.
func (x *Session) Watch(ctx adapter.Context, cursor json.RawMessage, emit func(adapter.Event) error) error {
	var last string
	seen := false
	if len(cursor) > 0 {
		var c struct {
			After string `json:"after"`
		}
		if json.Unmarshal(cursor, &c) == nil && c.After != "" {
			last, seen = c.After, true
		}
	}
	for {
		var err error
		last, seen, err = x.watchOnce(ctx, last, seen, emit)
		if err != nil {
			if ce := connectors.AsError(err); ce == nil || !ce.Retry {
				return err
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(x.o.poll()):
		}
	}
}

// WatchOnce is one poll, for tests: it gives the new cursor.
func (x *Session) WatchOnce(ctx adapter.Context, last string, seen bool, emit func(adapter.Event) error) (string, bool, error) {
	return x.watchOnce(ctx, last, seen, emit)
}

func (x *Session) watchOnce(ctx adapter.Context, last string, seen bool, emit func(adapter.Event) error) (string, bool, error) {
	types := enabled(nil)
	q := func() url.Values {
		v := url.Values{"limit": {"100"}}
		for _, t := range types {
			v.Add("types[]", t)
		}
		return v
	}
	if !seen {
		v := q()
		v.Set("limit", "1")
		var page struct {
			Data []sEvent `json:"data"`
		}
		if err := x.call(ctx, http.MethodGet, "/v1/events", v, "", &page); err != nil {
			return last, seen, err
		}
		if len(page.Data) > 0 {
			last = page.Data[0].ID
		}
		return last, true, nil
	}
	if last == "" {
		return x.watchAll(ctx, q, emit)
	}
	for {
		v := q()
		v.Set("ending_before", last)
		var page struct {
			Data    []sEvent `json:"data"`
			HasMore bool     `json:"has_more"`
		}
		if err := x.call(ctx, http.MethodGet, "/v1/events", v, "", &page); err != nil {
			if last != "" && isNotFound(err) { // the cursor's event is older than 30 days
				return "", false, nil
			}
			return last, seen, err
		}
		// The page is newest first: the events just after the cursor.
		for i := len(page.Data) - 1; i >= 0; i-- {
			e := page.Data[i]
			last = e.ID
			ev, ok, err := eventOf(e)
			if err != nil {
				continue // an object we cannot read is skipped, not retried forever
			}
			if !ok {
				continue
			}
			ev.Cursor, _ = json.Marshal(map[string]string{"after": last})
			if err := emit(ev); err != nil {
				return last, seen, err
			}
		}
		if !page.HasMore || len(page.Data) == 0 {
			return last, seen, nil
		}
	}
}

// watchAll emits every listed event, oldest first, for a source that
// started when the account had none: Stripe lists only newest first, so
// it pages back with starting_after (at most 1 000) before emitting.
func (x *Session) watchAll(ctx adapter.Context, q func() url.Values, emit func(adapter.Event) error) (string, bool, error) {
	var all []sEvent
	after := ""
	for range 10 {
		v := q()
		if after != "" {
			v.Set("starting_after", after)
		}
		var page struct {
			Data    []sEvent `json:"data"`
			HasMore bool     `json:"has_more"`
		}
		if err := x.call(ctx, http.MethodGet, "/v1/events", v, "", &page); err != nil {
			return "", true, err
		}
		all = append(all, page.Data...)
		if !page.HasMore || len(page.Data) == 0 {
			break
		}
		after = page.Data[len(page.Data)-1].ID
	}
	last := ""
	for i := len(all) - 1; i >= 0; i-- {
		e := all[i]
		last = e.ID
		ev, ok, err := eventOf(e)
		if err != nil || !ok {
			continue
		}
		ev.Cursor, _ = json.Marshal(map[string]string{"after": last})
		if err := emit(ev); err != nil {
			return last, true, err
		}
	}
	return last, true, nil
}
