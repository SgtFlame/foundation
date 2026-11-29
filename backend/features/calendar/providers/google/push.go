package google

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/SgtFlame/foundation/backend/features/calendar"
	"github.com/SgtFlame/foundation/backend/features/calendar/providers"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/connectors/hooks/verify"
)

// Push (forge 28j): Google's push channels. The Registrar opens a channel
// on each calendar the account can read (events.watch) when a trigger
// listens to eventChanged or eventRemoved, and one on the calendar list
// (calendarList.watch) for calendarsChanged, every one to the
// connection's hook URL with one token, the hook's signing secret. A
// registration expires with its first channel (Google's last up to a
// week); Foundation's reconcile pass asks for an Update a day before
// (connections.RenewBefore), which opens new channels and then stops the
// old ones, so a renewal tried again makes channels at most twice and
// both lots ping the same hook. A ping carries no payload: the Receiver
// checks its token and raises eventChanged for its calendar, and the sync
// lists the changes with its cursor.

// Google's push headers.
const (
	HeaderChannelID     = "X-Goog-Channel-ID"
	HeaderResourceID    = "X-Goog-Resource-ID"
	HeaderResourceURI   = "X-Goog-Resource-URI"
	HeaderResourceState = "X-Goog-Resource-State" // sync, exists, not_exists
	HeaderMessageNumber = "X-Goog-Message-Number"
)

// DefaultChannelTTL is how long a channel is asked to last: Google's
// longest for events.
const DefaultChannelTTL = 7 * 24 * time.Hour

// channel is one open push channel.
type channel struct {
	// Calendar is the watched calendar, empty for the calendar list.
	Calendar   string    `json:"calendar,omitempty"`
	ID         string    `json:"id"`
	ResourceID string    `json:"resourceId"`
	Expires    time.Time `json:"expires,omitzero"`
}

// registration is a registration's Data.
type registration struct {
	Channels []channel `json:"channels"`
}

type registrar struct{ o Options }

func random(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Register opens the channels under a new token.
func (r registrar) Register(ctx adapter.Context, conn adapter.Connection, hook string, events []string) (adapter.Registration, string, error) {
	secret := random(24)
	reg, err := r.open(ctx, conn, hook, events, secret)
	return reg, secret, err
}

// Update opens new channels under the token the connection keeps, then
// stops the old ones.
func (r registrar) Update(ctx adapter.Context, conn adapter.Connection, old adapter.Registration, hook string, events []string) (adapter.Registration, string, error) {
	st, err := readSettings(conn)
	if err != nil {
		return old, "", err
	}
	secret, changed := st.HookSecret, ""
	if secret == "" {
		secret = random(24)
		changed = secret
	}
	reg, err := r.open(ctx, conn, hook, events, secret)
	if err != nil {
		return old, "", err
	}
	r.stop(ctx, conn, old)
	return reg, changed, nil
}

// Unregister stops every channel.
func (r registrar) Unregister(ctx adapter.Context, conn adapter.Connection, reg adapter.Registration) error {
	r.stop(ctx, conn, reg)
	return nil
}

func (r registrar) open(ctx adapter.Context, conn adapter.Connection, hook string, events []string, secret string) (adapter.Registration, error) {
	x, err := open(conn, r.o)
	if err != nil {
		return adapter.Registration{}, err
	}
	ttl := r.o.ChannelTTL
	if ttl <= 0 {
		ttl = DefaultChannelTTL
	}
	watch := func(what, path, cal string) (channel, error) {
		body := map[string]any{"id": "axiom-" + random(12), "type": "web_hook", "address": hook, "token": secret,
			"params": map[string]string{"ttl": strconv.FormatInt(int64(ttl/time.Second), 10)}}
		var got struct {
			ID         string `json:"id"`
			ResourceID string `json:"resourceId"`
			Expiration string `json:"expiration"`
		}
		if _, err := x.c.call(ctx, what, http.MethodPost, path, nil, body, nil, &got); err != nil {
			return channel{}, err
		}
		return channel{Calendar: cal, ID: got.ID, ResourceID: got.ResourceID, Expires: expiration(got.Expiration)}, nil
	}
	var chans []channel
	fail := func(err error) (adapter.Registration, error) {
		r.stopAll(ctx, x, chans)
		return adapter.Registration{}, err
	}
	if slices.Contains(events, "eventChanged") || slices.Contains(events, "eventRemoved") {
		cals, err := x.calendars(ctx)
		if err != nil {
			return fail(err)
		}
		for _, c := range cals {
			if c.AccessRole == "freeBusyReader" {
				continue // its events cannot be read, so not watched
			}
			ch, err := watch("watching calendar "+c.ID, calPath(c.ID)+"/events/watch", c.ID)
			if err != nil {
				return fail(err)
			}
			chans = append(chans, ch)
		}
	}
	if slices.Contains(events, "calendarsChanged") {
		ch, err := watch("watching the calendar list", "/users/me/calendarList/watch", "")
		if err != nil {
			return fail(err)
		}
		chans = append(chans, ch)
	}
	reg := adapter.Registration{ID: "google:" + conn.ID}
	for _, ch := range chans {
		if !ch.Expires.IsZero() && (reg.ExpiresAt.IsZero() || ch.Expires.Before(reg.ExpiresAt)) {
			reg.ExpiresAt = ch.Expires
		}
	}
	reg.Data, _ = json.Marshal(registration{Channels: chans})
	return reg, nil
}

func (r registrar) stop(ctx adapter.Context, conn adapter.Connection, reg adapter.Registration) {
	var data registration
	_ = json.Unmarshal(reg.Data, &data)
	if len(data.Channels) == 0 {
		return
	}
	x, err := open(conn, r.o)
	if err != nil {
		ctx.Log.Warn(ctx, "the old push channels could not be stopped and will expire: %v", err)
		return
	}
	r.stopAll(ctx, x, data.Channels)
}

// stopAll stops channels; one Google no longer knows is stopped already,
// and one that cannot be stopped expires on its own.
func (r registrar) stopAll(ctx adapter.Context, x *Session, chans []channel) {
	for _, ch := range chans {
		_, err := x.c.call(ctx, "stopping a push channel", http.MethodPost, "/channels/stop", nil, map[string]string{"id": ch.ID, "resourceId": ch.ResourceID}, nil, nil)
		if err != nil && codeOf(err) != connectors.CodeNotFound {
			ctx.Log.Warn(ctx, "push channel %s could not be stopped and will expire: %v", ch.ID, err)
		}
	}
}

type receiver struct{}

// Receive checks a ping's channel token and raises eventChanged for its
// calendar, or calendarsChanged for the calendar list; the first ping of
// a channel (sync) raises nothing. The event's id is the channel's and
// the message number, so a ping Google sends again is one event.
func (receiver) Receive(ctx adapter.Context, conn adapter.Connection, cb adapter.Callback) ([]adapter.Event, error) {
	st, err := readSettings(conn)
	if err != nil {
		return nil, err
	}
	if err := verify.Verify(verify.GoogleChannel, st.HookSecret, cb.Header, cb.Body, cb.ReceivedAt); err != nil {
		return nil, providers.Errorf(connectors.CodeAuth, "the ping's channel token: %v", err)
	}
	if strings.EqualFold(cb.Header.Get(HeaderResourceState), "sync") {
		return nil, nil
	}
	chanID, n := cb.Header.Get(HeaderChannelID), cb.Header.Get(HeaderMessageNumber)
	if chanID == "" || n == "" {
		return nil, providers.Errorf(connectors.CodeInvalid, "the ping names no channel or message number")
	}
	id := chanID + "-" + n
	at := cb.ReceivedAt
	if at.IsZero() {
		at = time.Now().UTC()
	}
	u, err := url.Parse(cb.Header.Get(HeaderResourceURI))
	if err != nil {
		return nil, providers.Errorf(connectors.CodeInvalid, "the ping's resource is not readable")
	}
	path := u.EscapedPath()
	if strings.HasSuffix(path, "/users/me/calendarList") {
		payload, _ := json.Marshal(map[string]string{"id": id})
		return []adapter.Event{{Contract: calendar.EventsRef, Name: "calendarsChanged", ID: id, Payload: payload, At: at}}, nil
	}
	_, rest, ok := strings.Cut(path, "/calendars/")
	cal, _, ok2 := strings.Cut(rest, "/events")
	if !ok || !ok2 || cal == "" {
		return nil, providers.Errorf(connectors.CodeInvalid, "the ping's resource %q is not a calendar's events", u.Path)
	}
	if c, err := url.PathUnescape(cal); err == nil {
		cal = c
	}
	payload, _ := json.Marshal(map[string]string{"id": id, "calendar": cal})
	return []adapter.Event{{Contract: calendar.EventsRef, Name: "eventChanged", ID: id, Payload: payload, At: at}}, nil
}
