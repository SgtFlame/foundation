package microsoft

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/SgtFlame/foundation/backend/features/calendar"
	"github.com/SgtFlame/foundation/backend/features/calendar/providers"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/connectors/hooks/verify"
)

// Push (forge 28k): Graph's change notifications. The Registrar makes a
// subscription on each of the account's calendars (/me/calendars/{id}/
// events) when a trigger listens to eventChanged or eventRemoved, each to
// the connection's hook URL with ?calendar=<id> added (a notification
// names the event, not its calendar) and one clientState, the hook's
// signing secret. Graph checks the URL first with ?validationToken=,
// which the hook's Challenger echoes. A subscription to Outlook events
// lasts under three days; Foundation's reconcile pass asks for an Update
// a day before the first ends (connections.RenewBefore), which renews
// each in place (PATCH expirationDateTime), so a renewal tried again
// makes no second subscription. Graph has no subscription for the
// calendar list, so calendarsChanged is not pushed.

// DefaultSubscriptionTTL is how long a subscription is asked to last:
// Graph's longest for Outlook events is 4230 minutes.
const DefaultSubscriptionTTL = 4200 * time.Minute

// subscription is one change notification subscription.
type subscription struct {
	ID       string    `json:"id"`
	Calendar string    `json:"calendar"`
	URL      string    `json:"url"`
	Expires  time.Time `json:"expires,omitzero"`
}

// registration is a registration's Data.
type registration struct {
	Subscriptions []subscription `json:"subscriptions"`
}

type registrar struct{ o Options }

func random(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// notifyURL is the hook URL a calendar's notifications go to.
func notifyURL(hook, cal string) string {
	sep := "?"
	if strings.Contains(hook, "?") {
		sep = "&"
	}
	return hook + sep + "calendar=" + url.QueryEscape(cal)
}

func wantsEvents(events []string) bool {
	return slices.Contains(events, "eventChanged") || slices.Contains(events, "eventRemoved")
}

// Register makes the subscriptions under a new clientState.
func (r registrar) Register(ctx adapter.Context, conn adapter.Connection, hook string, events []string) (adapter.Registration, string, error) {
	secret := random(32)
	reg, err := r.sync(ctx, conn, nil, hook, events, secret)
	return reg, secret, err
}

// Update renews each subscription in place, makes those a new calendar
// needs and removes those of calendars that are gone; with no kept
// clientState it makes them all again under a new one.
func (r registrar) Update(ctx adapter.Context, conn adapter.Connection, old adapter.Registration, hook string, events []string) (adapter.Registration, string, error) {
	st, err := readSettings(conn)
	if err != nil {
		return old, "", err
	}
	var data registration
	_ = json.Unmarshal(old.Data, &data)
	secret, changed := st.HookSecret, ""
	if secret == "" {
		secret = random(32)
		changed = secret
		reg, err := r.sync(ctx, conn, nil, hook, events, secret)
		if err != nil {
			return old, "", err
		}
		r.stop(ctx, conn, data.Subscriptions)
		return reg, changed, nil
	}
	reg, err := r.sync(ctx, conn, data.Subscriptions, hook, events, secret)
	if err != nil {
		return old, "", err
	}
	return reg, changed, nil
}

// Unregister removes every subscription.
func (r registrar) Unregister(ctx adapter.Context, conn adapter.Connection, reg adapter.Registration) error {
	var data registration
	_ = json.Unmarshal(reg.Data, &data)
	r.stop(ctx, conn, data.Subscriptions)
	return nil
}

func (r registrar) ttl() time.Duration {
	if r.o.SubscriptionTTL > 0 {
		return r.o.SubscriptionTTL
	}
	return DefaultSubscriptionTTL
}

// sync makes the subscriptions what the calendars need, renewing kept
// ones; when one cannot be made, those it made are removed.
func (r registrar) sync(ctx adapter.Context, conn adapter.Connection, kept []subscription, hook string, events []string, secret string) (adapter.Registration, error) {
	x, err := open(conn, r.o)
	if err != nil {
		return adapter.Registration{}, err
	}
	expires := r.o.now().Add(r.ttl()).UTC()
	var subs, made []subscription
	fail := func(err error) (adapter.Registration, error) {
		r.stopWith(ctx, x, made)
		return adapter.Registration{}, err
	}
	byCal := map[string]subscription{}
	for _, s := range kept {
		byCal[s.Calendar] = s
	}
	keep := map[string]bool{}
	if wantsEvents(events) {
		cals, err := x.calendars(ctx)
		if err != nil {
			return fail(err)
		}
		for _, c := range cals {
			u := notifyURL(hook, c.ID)
			if s, ok := byCal[c.ID]; ok && s.URL == u {
				var got struct {
					Expiration string `json:"expirationDateTime"`
				}
				a, err := x.c.call(ctx, "renewing a change subscription", http.MethodPatch, "/subscriptions/"+url.PathEscape(s.ID), nil,
					map[string]string{"expirationDateTime": expires.Format(time.RFC3339)}, nil, &got)
				switch {
				case err == nil:
					s.Expires = parseTime(got.Expiration, expires)
					subs = append(subs, s)
					keep[s.ID] = true
					continue
				case a.status != http.StatusNotFound:
					return fail(err)
				}
				// Graph dropped it: make it again below.
			}
			body := map[string]any{"changeType": "created,updated,deleted", "notificationUrl": u, "resource": "/me/calendars/" + c.ID + "/events",
				"expirationDateTime": expires.Format(time.RFC3339), "clientState": secret, "latestSupportedTlsVersion": "v1_2"}
			var got struct {
				ID         string `json:"id"`
				Expiration string `json:"expirationDateTime"`
			}
			if a, err := x.c.call(ctx, "subscribing to calendar "+c.Name, http.MethodPost, "/subscriptions", nil, body, nil, &got); err != nil {
				if c.IsDefaultCalendar || a.code() != "ExtensionError" {
					return fail(err)
				}
				// Graph refuses some shared calendars: they are caught up by
				// the daily sync instead.
				ctx.Log.Warn(ctx, "calendar %s takes no change notifications: %v", c.ID, err)
				continue
			}
			s := subscription{ID: got.ID, Calendar: c.ID, URL: u, Expires: parseTime(got.Expiration, expires)}
			made = append(made, s)
			subs = append(subs, s)
		}
	}
	var stale []subscription
	for _, s := range kept {
		if !keep[s.ID] {
			stale = append(stale, s)
		}
	}
	r.stopWith(ctx, x, stale)
	reg := adapter.Registration{ID: "microsoft:" + conn.ID}
	for _, s := range subs {
		if !s.Expires.IsZero() && (reg.ExpiresAt.IsZero() || s.Expires.Before(reg.ExpiresAt)) {
			reg.ExpiresAt = s.Expires
		}
	}
	reg.Data, _ = json.Marshal(registration{Subscriptions: subs})
	return reg, nil
}

func parseTime(s string, def time.Time) time.Time {
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t.UTC()
	}
	return def
}

func (r registrar) stop(ctx adapter.Context, conn adapter.Connection, subs []subscription) {
	if len(subs) == 0 {
		return
	}
	x, err := open(conn, r.o)
	if err != nil {
		ctx.Log.Warn(ctx, "the old change subscriptions could not be removed and will expire: %v", err)
		return
	}
	r.stopWith(ctx, x, subs)
}

// stopWith removes subscriptions; one Graph no longer knows is removed
// already, and one that cannot be removed expires on its own.
func (r registrar) stopWith(ctx adapter.Context, x *Session, subs []subscription) {
	for _, s := range subs {
		a, err := x.c.do(ctx, "removing a change subscription", http.MethodDelete, "/subscriptions/"+url.PathEscape(s.ID), nil, nil, nil)
		if err == nil && (a.status/100 == 2 || a.status == http.StatusNotFound) {
			continue
		}
		if err == nil {
			err = a.fail("removing a change subscription")
		}
		ctx.Log.Warn(ctx, "change subscription %s could not be removed and will expire: %v", s.ID, err)
	}
}

type receiver struct{}

// Challenge answers Graph's check of a new subscription's URL: the
// validationToken it sent, as plain text.
func (receiver) Challenge(cb adapter.Callback) (adapter.Answer, bool) {
	q, err := url.ParseQuery(cb.Query)
	if err != nil {
		return adapter.Answer{}, false
	}
	tok := q.Get("validationToken")
	if tok == "" {
		return adapter.Answer{}, false
	}
	return adapter.Answer{ContentType: "text/plain", Body: tok}, true
}

// notification is one of a callback's change notifications.
type notification struct {
	SubscriptionID string `json:"subscriptionId"`
	ChangeType     string `json:"changeType"` // created, updated, deleted
	Resource       string `json:"resource"`
	ResourceData   struct {
		ID   string `json:"id"`
		Etag string `json:"@odata.etag"`
	} `json:"resourceData"`
}

// Receive checks every notification's clientState and raises
// eventChanged for each (the calendar app's trigger listens to it, also
// for a delete) and eventRemoved for a delete. An event's id is made from
// the subscription, the change, the event and its etag, so a notification
// Graph sends again is one event.
func (receiver) Receive(ctx adapter.Context, conn adapter.Connection, cb adapter.Callback) ([]adapter.Event, error) {
	st, err := readSettings(conn)
	if err != nil {
		return nil, err
	}
	if err := verify.Verify(verify.GraphClientState, st.HookSecret, cb.Header, cb.Body, cb.ReceivedAt); err != nil {
		return nil, providers.Errorf(connectors.CodeAuth, "the notification's clientState: %v", err)
	}
	q, _ := url.ParseQuery(cb.Query)
	cal := q.Get("calendar")
	if cal == "" {
		return nil, providers.Errorf(connectors.CodeInvalid, "the notification's URL names no calendar")
	}
	var body struct {
		Value []notification `json:"value"`
	}
	if err := json.Unmarshal(cb.Body, &body); err != nil {
		return nil, providers.Errorf(connectors.CodeInvalid, "the notifications are not readable")
	}
	at := cb.ReceivedAt
	if at.IsZero() {
		at = time.Now().UTC()
	}
	var out []adapter.Event
	for _, n := range body.Value {
		event := n.ResourceData.ID
		if event == "" {
			if i := strings.LastIndex(n.Resource, "/"); i >= 0 {
				event = strings.TrimSuffix(strings.TrimPrefix(n.Resource[i+1:], "Events('"), "')")
			}
		}
		sum := sha256.Sum256([]byte(n.SubscriptionID + "|" + n.ChangeType + "|" + event + "|" + n.ResourceData.Etag))
		id := "ms-" + hex.EncodeToString(sum[:16])
		changed := map[string]string{"id": id, "calendar": cal, "event": event}
		if n.ResourceData.Etag != "" {
			changed["etag"] = n.ResourceData.Etag
		}
		payload, _ := json.Marshal(changed)
		out = append(out, adapter.Event{Contract: calendar.EventsRef, Name: "eventChanged", ID: id, Payload: payload, At: at})
		if strings.EqualFold(n.ChangeType, "deleted") {
			payload, _ := json.Marshal(map[string]string{"id": id + "-removed", "calendar": cal, "event": event})
			out = append(out, adapter.Event{Contract: calendar.EventsRef, Name: "eventRemoved", ID: id + "-removed", Payload: payload, At: at})
		}
	}
	return out, nil
}
