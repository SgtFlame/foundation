// Package google is the calendar.google connector type (forge 28j):
// calendar.events@1 on the Google Calendar API (v3), signed in with
// Google through the connection's OAuth sign-in.
//
//   - Calendars: calendarList.list; a calendar's id is Google's (the
//     primary one's is the account's email, which is also the
//     connection's own attendee entry).
//   - event.list: a window is events.list with timeMin/timeMax and
//     singleEvents=false, so a series comes once as its master with its
//     rule, beside its exceptions (a cancelled occurrence is an exception
//     with status cancelled); its cursor is a sync token taken before the
//     window is read. A cursor is events.list with syncToken; Google's
//     410 Gone is cursor_expired.
//   - event.create: events.insert under an id made from our key (base32hex
//     of its hash), so a retry is a 409 that reads what the first made; an
//     exception is the occurrence's instance (<series>_<original start>)
//     written in place.
//   - event.update and event.delete: with If-Match (412 is conflict);
//     event.respond patches only the account's own attendee entry.
//   - freeBusy: freeBusy.query, for the account's calendars and people.
//   - Push (push.go): a Registrar opening a channel per calendar
//     (events.watch) and one on the calendar list, renewed by Foundation's
//     reconcile pass before they expire, and a Receiver turning Google's
//     pings into eventChanged and calendarsChanged.
package google

import (
	"bytes"
	"crypto/sha256"
	"encoding/base32"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SgtFlame/foundation/backend/features/calendar"
	"github.com/SgtFlame/foundation/backend/features/calendar/providers"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	oauthproviders "github.com/SgtFlame/foundation/backend/features/connectors/oauth/providers"
)

// TypeID is the connector type.
const TypeID = "calendar.google"

// BaseURL is the Google Calendar API's.
const BaseURL = "https://www.googleapis.com/calendar/v3"

// SettingsSchema is calendar.google's settings: nothing but the sign-in.
const SettingsSchema = `{"type":"object","properties":{}}`

// Type is calendar.google.
func Type() connectors.Type {
	return connectors.Type{
		ID: TypeID, Contracts: []string{calendar.EventsRef}, Source: connectors.SourceBuiltin, Settings: json.RawMessage(SettingsSchema),
		Receives: "google-channel",
		OAuth: &connectors.OAuth{Provider: oauthproviders.Google, Scopes: []string{oauthproviders.GoogleCalendar},
			Extra: map[string]string{"access_type": "offline", "prompt": "consent"}},
		Meta: connectors.Meta{Title: "Google Calendar", Description: "The calendars of a Google account, signed in with Google: implements calendar.events@1 with the account's calendar list, events by window (a series once, with its rule) or by sync token, keyed creates, etag-checked updates and deletes, answering invitations as the account and free/busy. Changes are pushed by Google to the connection's hook, so a trigger on eventChanged hears of them within seconds once the deployment has a public URL.", Tags: []string{"calendar", "google", "gmail", "workspace"}},
	}
}

// Settings are what a connection resolves to: the access token the
// sign-in gave, and the push channels' token once registered.
type Settings struct {
	AccessToken string `json:"accessToken"`
	ExpiresAt   string `json:"expiresAt"`
	HookSecret  string `json:"hookSecret"`
}

// Options are for tests: HTTP the client, Base the API's address (BaseURL
// when empty), Now the clock, ChannelTTL how long a push channel is asked
// to last (a week when zero).
type Options struct {
	HTTP       *http.Client
	Base       string
	Now        func() time.Time
	ChannelTTL time.Duration
}

func (o Options) base() string {
	if o.Base != "" {
		return strings.TrimRight(o.Base, "/")
	}
	return BaseURL
}

func (o Options) now() time.Time {
	if o.Now != nil {
		return o.Now()
	}
	return time.Now()
}

// Impl is the adapter implementation: calls, the push channels' Registrar
// and the pings' Receiver.
func Impl(o Options) adapter.Impl {
	return adapter.Impl{Type: TypeID,
		Open: func(ctx adapter.Context, conn adapter.Connection) (adapter.Session, error) {
			return open(conn, o)
		},
		Register: registrar{o},
		Receive:  receiver{},
	}
}

func readSettings(conn adapter.Connection) (Settings, error) {
	var st Settings
	if len(conn.Settings) > 0 {
		if err := json.Unmarshal(conn.Settings, &st); err != nil {
			return st, providers.Errorf(connectors.CodeInvalid, "the connection's settings are not valid: %v", err)
		}
	}
	return st, nil
}

func open(conn adapter.Connection, o Options) (*Session, error) {
	st, err := readSettings(conn)
	if err != nil {
		return nil, err
	}
	if st.AccessToken == "" {
		return nil, providers.Errorf(connectors.CodeAuth, "the connection is not signed in to Google: sign in on its form")
	}
	hc := &http.Client{Timeout: providers.DefaultTimeout}
	if o.HTTP != nil {
		hc = o.HTTP
	}
	return &Session{o: o, c: &client{base: o.base(), token: st.AccessToken, hc: hc}}, nil
}

// Session is one connection's account.
type Session struct {
	o Options
	c *client

	mu   sync.Mutex
	cals map[string]gCalendar // by id
	self string               // the primary calendar's id: the account's email
}

func (x *Session) Close() error { return nil }

// client speaks the API's JSON with the access token.
type client struct {
	base  string
	token string
	hc    *http.Client
}

// maxBody caps one answer read.
const maxBody = 16 << 20

// gError is Google's error body.
type gError struct {
	Error struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Errors  []struct {
			Domain string `json:"domain"`
			Reason string `json:"reason"`
		} `json:"errors"`
	} `json:"error"`
}

// answer is a response read whole.
type answer struct {
	status int
	header http.Header
	body   []byte
}

// do sends a request (body marshalled when not nil) and reads the answer;
// it fails only when the service cannot be reached.
func (c *client) do(ctx adapter.Context, what, method, path string, q url.Values, body any, h map[string]string) (answer, error) {
	u := c.base + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	var rd io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return answer{}, providers.Errorf(connectors.CodeInvalid, "%s: %v", what, err)
		}
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return answer{}, providers.Errorf(connectors.CodeInvalid, "%s: %v", what, err)
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range h {
		req.Header.Set(k, v)
	}
	res, err := c.hc.Do(req)
	if err != nil {
		return answer{}, providers.Transport(what, err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxBody))
	if err != nil {
		return answer{}, providers.Transport(what, err)
	}
	return answer{status: res.StatusCode, header: res.Header, body: raw}, nil
}

// fail turns a refused answer into a connector error: Google's rate limit
// reasons (403 or 429) are rateLimited, other 403s and 401 auth, 412
// conflict, 410 notFound (a sync token's is turned into cursor_expired by
// its caller).
func (a answer) fail(what string) error {
	var e gError
	_ = json.Unmarshal(a.body, &e)
	reason := ""
	if len(e.Error.Errors) > 0 {
		reason = e.Error.Errors[0].Reason
	}
	switch reason {
	case "rateLimitExceeded", "userRateLimitExceeded", "quotaExceeded":
		return providers.Errorf(connectors.CodeRateLimited, "%s: Google refused: %s (%s)", what, e.Error.Message, reason)
	}
	return providers.Status(a.status, what, e.Error.Message)
}

// call sends a request and decodes a 2xx answer into out.
func (c *client) call(ctx adapter.Context, what, method, path string, q url.Values, body any, h map[string]string, out any) (answer, error) {
	a, err := c.do(ctx, what, method, path, q, body, h)
	if err != nil {
		return a, err
	}
	if a.status/100 != 2 {
		return a, a.fail(what)
	}
	if out != nil && len(a.body) > 0 {
		if err := json.Unmarshal(a.body, out); err != nil {
			return a, providers.Errorf(connectors.CodeUnavailable, "%s: Google's answer is not readable: %v", what, err)
		}
	}
	return a, nil
}

func codeOf(err error) string {
	if e := connectors.AsError(err); e != nil {
		return e.Code
	}
	return ""
}

func calPath(cal string) string { return "/calendars/" + url.PathEscape(cal) }

func eventPath(cal, id string) string { return calPath(cal) + "/events/" + url.PathEscape(id) }

// calendars lists the account's calendars, kept for the session.
func (x *Session) calendars(ctx adapter.Context) ([]gCalendar, error) {
	var out []gCalendar
	q := url.Values{"maxResults": {"250"}}
	for {
		var page struct {
			Items         []gCalendar `json:"items"`
			NextPageToken string      `json:"nextPageToken"`
		}
		if _, err := x.c.call(ctx, "listing the calendars", http.MethodGet, "/users/me/calendarList", q, nil, nil, &page); err != nil {
			return nil, err
		}
		for _, c := range page.Items {
			if !c.Deleted {
				out = append(out, c)
			}
		}
		if page.NextPageToken == "" {
			break
		}
		q.Set("pageToken", page.NextPageToken)
	}
	m := map[string]gCalendar{}
	self := ""
	for _, c := range out {
		m[c.ID] = c
		if c.Primary {
			self = c.ID
		}
	}
	x.mu.Lock()
	x.cals, x.self = m, self
	x.mu.Unlock()
	return out, nil
}

// calendar finds a calendar by id ("" or primary is the primary one).
func (x *Session) calendar(ctx adapter.Context, id string) (gCalendar, error) {
	find := func() (gCalendar, bool) {
		x.mu.Lock()
		defer x.mu.Unlock()
		if id == "" || id == "primary" {
			c, ok := x.cals[x.self]
			return c, ok && x.self != ""
		}
		c, ok := x.cals[id]
		return c, ok
	}
	if c, ok := find(); ok {
		return c, nil
	}
	if _, err := x.calendars(ctx); err != nil {
		return gCalendar{}, err
	}
	if c, ok := find(); ok {
		return c, nil
	}
	return gCalendar{}, providers.Errorf(connectors.CodeNotFound, "the account has no calendar %q", id)
}

// selfEmail is the account's own email.
func (x *Session) selfEmail(ctx adapter.Context) string {
	x.mu.Lock()
	self := x.self
	x.mu.Unlock()
	if self == "" {
		if _, err := x.calendars(ctx); err == nil {
			x.mu.Lock()
			self = x.self
			x.mu.Unlock()
		}
	}
	return self
}

// Call runs one calendar.events operation.
func (x *Session) Call(ctx adapter.Context, op string, args json.RawMessage) (json.RawMessage, error) {
	var a struct {
		Calendar  string            `json:"calendar"`
		ID        string            `json:"id"`
		Key       string            `json:"key"`
		Etag      string            `json:"etag"`
		Event     *calendar.Event   `json:"event"`
		Set       json.RawMessage   `json:"set"`
		Answer    string            `json:"answer"`
		Comment   string            `json:"comment"`
		Cursor    string            `json:"cursor"`
		Window    *providers.Window `json:"window"`
		Calendars []string          `json:"calendars"`
		People    []string          `json:"people"`
	}
	if len(args) > 0 {
		if err := json.Unmarshal(args, &a); err != nil {
			return nil, providers.Errorf(connectors.CodeInvalid, "%v", err)
		}
	}
	switch op {
	case "check":
		if _, err := x.calendar(ctx, "primary"); err != nil {
			return nil, err
		}
		return json.Marshal(map[string]bool{"ok": true})
	case "calendar.list":
		cals, err := x.calendars(ctx)
		if err != nil {
			return nil, err
		}
		out := []calendar.Calendar{}
		for _, c := range cals {
			out = append(out, toCalendar(c))
		}
		return json.Marshal(map[string]any{"calendars": out})
	case "freeBusy":
		return x.freeBusy(ctx, a.Calendars, a.People, a.Window)
	}
	c, err := x.calendar(ctx, a.Calendar)
	if err != nil {
		return nil, err
	}
	switch op {
	case "event.list":
		return x.list(ctx, c, a.Window, a.Cursor)
	case "event.get":
		g, err := x.get(ctx, c, a.ID)
		if err != nil {
			return nil, err
		}
		return x.marshal(g, c)
	case "event.create":
		if a.Event == nil || a.Key == "" {
			return nil, providers.Errorf(connectors.CodeInvalid, "give the key and the event")
		}
		return x.create(ctx, c, a.Key, *a.Event)
	case "event.update":
		return x.update(ctx, c, a.ID, a.Etag, a.Set)
	case "event.delete":
		return x.remove(ctx, c, a.ID, a.Etag)
	case "event.respond":
		return x.respond(ctx, c, a.ID, a.Answer, a.Comment)
	}
	return nil, providers.Errorf(connectors.CodeNotSupported, "calendar.google has no operation %q", op)
}

func (x *Session) marshal(g gEvent, c gCalendar) (json.RawMessage, error) {
	ev, err := toEvent(g, c.ID, c.TimeZone)
	if err != nil {
		return nil, providers.Errorf(connectors.CodeUnavailable, "%v", err)
	}
	return json.Marshal(ev)
}

// get reads one event; a deleted one (Google keeps it cancelled for a
// while) is notFound, while a cancelled occurrence is an exception.
func (x *Session) get(ctx adapter.Context, c gCalendar, id string) (gEvent, error) {
	var g gEvent
	if _, err := x.c.call(ctx, "reading the event", http.MethodGet, eventPath(c.ID, id), nil, nil, nil, &g); err != nil {
		return g, err
	}
	if g.Status == calendar.StatusCancelled && g.RecurringEventID == "" {
		return g, providers.Errorf(connectors.CodeNotFound, "reading the event: event %s was deleted", id)
	}
	return g, nil
}

// EventID is the Google event id made from our key: base32hex, lower
// case, as Google's ids must be (a to v and digits, 5 to 1024 long).
func EventID(key string) string {
	sum := sha256.Sum256([]byte(key))
	return strings.ToLower(base32.HexEncoding.WithPadding(base32.NoPadding).EncodeToString(sum[:20]))
}

func (x *Session) create(ctx adapter.Context, c gCalendar, key string, ev calendar.Event) (json.RawMessage, error) {
	if err := providers.Valid(ev); err != nil {
		return nil, err
	}
	g, err := fromEvent(ev)
	if err != nil {
		return nil, providers.Errorf(connectors.CodeInvalid, "%v", err)
	}
	if ev.SeriesID != "" {
		// An exception is its occurrence's instance, written in place.
		if ev.RecurrenceID == "" {
			return nil, providers.Errorf(connectors.CodeInvalid, "an exception needs its recurrenceId")
		}
		var got gEvent
		if _, err := x.c.call(ctx, "saving the exception", http.MethodPatch, eventPath(c.ID, instanceID(ev.SeriesID, ev.RecurrenceID)), nil, g, nil, &got); err != nil {
			return nil, err
		}
		return x.marshal(got, c)
	}
	g.ID = EventID(key)
	var got gEvent
	a, err := x.c.call(ctx, "creating the event", http.MethodPost, calPath(c.ID)+"/events", nil, g, nil, &got)
	if a.status == http.StatusConflict {
		// Made by an earlier try of the same key: read it back.
		existing, err := x.get(ctx, c, g.ID)
		if err != nil {
			return nil, err
		}
		return x.marshal(existing, c)
	}
	if err != nil {
		return nil, err
	}
	return x.marshal(got, c)
}

func (x *Session) update(ctx adapter.Context, c gCalendar, id, etag string, set json.RawMessage) (json.RawMessage, error) {
	if len(set) == 0 {
		return nil, providers.Errorf(connectors.CodeInvalid, "give set")
	}
	cur, err := x.get(ctx, c, id)
	if err != nil {
		return nil, err
	}
	if etag != "" && etag != cur.Etag {
		return nil, providers.Errorf(connectors.CodeConflict, "the event changed at the service since the version this change was based on")
	}
	before, err := toEvent(cur, c.ID, c.TimeZone)
	if err != nil {
		return nil, providers.Errorf(connectors.CodeUnavailable, "%v", err)
	}
	ev, err := providers.Merge(before, set)
	if err != nil {
		return nil, err
	}
	if err := providers.Valid(ev); err != nil {
		return nil, err
	}
	g, err := fromEvent(ev)
	if err != nil {
		return nil, providers.Errorf(connectors.CodeInvalid, "%v", err)
	}
	g.Sequence = 0 // Google keeps the sequence itself
	if cur.RecurringEventID != "" {
		g.Recurrence = nil
	}
	if etag == "" {
		etag = cur.Etag
	}
	var got gEvent
	if _, err := x.c.call(ctx, "saving the event", http.MethodPut, eventPath(c.ID, id), nil, g, map[string]string{"If-Match": etag}, &got); err != nil {
		return nil, err
	}
	return x.marshal(got, c)
}

func (x *Session) remove(ctx adapter.Context, c gCalendar, id, etag string) (json.RawMessage, error) {
	gone := func() (json.RawMessage, error) { return json.Marshal(map[string]bool{"deleted": false}) }
	cur, err := x.get(ctx, c, id)
	switch {
	case codeOf(err) == connectors.CodeNotFound:
		return gone()
	case err != nil:
		return nil, err
	case cur.Status == calendar.StatusCancelled:
		return gone() // an occurrence cancelled already
	}
	if etag != "" && etag != cur.Etag {
		return nil, providers.Errorf(connectors.CodeConflict, "the event changed at the service since the version this delete was based on")
	}
	if etag == "" {
		etag = cur.Etag
	}
	a, err := x.c.do(ctx, "deleting the event", http.MethodDelete, eventPath(c.ID, id), nil, nil, map[string]string{"If-Match": etag})
	if err != nil {
		return nil, err
	}
	switch {
	case a.status == http.StatusNotFound || a.status == http.StatusGone:
		return gone()
	case a.status/100 != 2:
		return nil, a.fail("deleting the event")
	}
	return json.Marshal(map[string]bool{"deleted": true})
}

func (x *Session) respond(ctx adapter.Context, c gCalendar, id, answer, comment string) (json.RawMessage, error) {
	cur, err := x.get(ctx, c, id)
	if err != nil {
		return nil, err
	}
	ev, err := toEvent(cur, c.ID, c.TimeZone)
	if err != nil {
		return nil, providers.Errorf(connectors.CodeUnavailable, "%v", err)
	}
	self := x.selfEmail(ctx)
	for _, at := range cur.Attendees {
		if at.Self {
			self = at.Email
		}
	}
	if err := providers.Answer(&ev, self, answer, comment); err != nil {
		return nil, err
	}
	atts := make([]gAttendee, len(cur.Attendees))
	copy(atts, cur.Attendees)
	for i := range atts {
		if strings.EqualFold(atts[i].Email, self) {
			atts[i].ResponseStatus, atts[i].Comment = answer, comment
		}
	}
	var got gEvent
	if _, err := x.c.call(ctx, "answering the invitation", http.MethodPatch, eventPath(c.ID, id), nil, map[string]any{"attendees": atts},
		map[string]string{"If-Match": cur.Etag}, &got); err != nil {
		return nil, err
	}
	return x.marshal(got, c)
}

// eventsPage is one events.list page.
type eventsPage struct {
	Items         []gEvent `json:"items"`
	NextPageToken string   `json:"nextPageToken"`
	NextSyncToken string   `json:"nextSyncToken"`
}

// pages runs events.list to its last page.
func (x *Session) pages(ctx adapter.Context, what string, c gCalendar, q url.Values, each func([]gEvent)) (string, error) {
	q.Set("maxResults", "2500")
	for {
		var page eventsPage
		if a, err := x.c.call(ctx, what, http.MethodGet, calPath(c.ID)+"/events", q, nil, nil, &page); err != nil {
			if a.status == http.StatusGone {
				return "", providers.Errorf(connectors.CodeInvalid, "%s: Google's sync token is too old; list the window again", calendar.CodeCursorExpired)
			}
			return "", err
		}
		if each != nil {
			each(page.Items)
		}
		if page.NextPageToken == "" {
			return page.NextSyncToken, nil
		}
		q.Set("pageToken", page.NextPageToken)
	}
}

// token takes a sync token for changes after now, reading only the pages'
// tokens (fields), since a token comes after the last page.
func (x *Session) token(ctx adapter.Context, c gCalendar) (string, error) {
	t, err := x.pages(ctx, "starting a sync", c, url.Values{"fields": {"nextPageToken,nextSyncToken"}}, nil)
	if err == nil && t == "" {
		err = providers.Errorf(connectors.CodeUnavailable, "starting a sync: Google gave no sync token")
	}
	return t, err
}

func (x *Session) list(ctx adapter.Context, c gCalendar, win *providers.Window, cur string) (json.RawMessage, error) {
	if cur != "" {
		events, removed := []calendar.Event{}, []string{}
		var bad error
		next, err := x.pages(ctx, "listing changes", c, url.Values{"syncToken": {cur}}, func(items []gEvent) {
			for _, g := range items {
				if g.Status == calendar.StatusCancelled && g.RecurringEventID == "" {
					removed = append(removed, g.ID)
					continue
				}
				ev, err := toEvent(g, c.ID, c.TimeZone)
				if err != nil {
					bad = err
					continue
				}
				events = append(events, ev)
			}
		})
		if err != nil {
			return nil, err
		}
		if bad != nil {
			ctx.Log.Warn(ctx, "a changed event could not be read: %v", bad)
		}
		return json.Marshal(map[string]any{"events": events, "removed": removed, "cursor": next})
	}
	if win == nil {
		return nil, providers.Errorf(connectors.CodeInvalid, "give a window or a cursor")
	}
	w, err := win.Parse()
	if err != nil {
		return nil, err
	}
	// The token first, so a change made while the window is read comes
	// again in the next delta rather than never.
	next, err := x.token(ctx, c)
	if err != nil {
		return nil, err
	}
	q := url.Values{"timeMin": {w.From.UTC().Format(time.RFC3339)}, "timeMax": {w.To.UTC().Format(time.RFC3339)}, "singleEvents": {"false"}, "showDeleted": {"false"}}
	events := []calendar.Event{}
	if _, err := x.pages(ctx, "listing events", c, q, func(items []gEvent) {
		for _, g := range items {
			ev, err := toEvent(g, c.ID, c.TimeZone)
			if err != nil {
				ctx.Log.Warn(ctx, "an event could not be read: %v", err)
				continue
			}
			events = append(events, ev)
		}
	}); err != nil {
		return nil, err
	}
	// Masters before their exceptions, as the other types give them.
	sort.SliceStable(events, func(i, j int) bool { return events[i].SeriesID == "" && events[j].SeriesID != "" })
	return json.Marshal(map[string]any{"events": events, "removed": []string{}, "cursor": next})
}

func (x *Session) freeBusy(ctx adapter.Context, cals, people []string, win *providers.Window) (json.RawMessage, error) {
	if win == nil {
		return nil, providers.Errorf(connectors.CodeInvalid, "give a window")
	}
	w, err := win.Parse()
	if err != nil {
		return nil, err
	}
	whos := append(append([]string{}, cals...), people...)
	if len(whos) == 0 {
		return json.Marshal(map[string]any{"freeBusy": []calendar.FreeBusy{}})
	}
	ids := make([]string, len(whos))
	items := []map[string]string{}
	for i, who := range whos {
		ids[i] = who
		if who == "primary" {
			if self := x.selfEmail(ctx); self != "" {
				ids[i] = self
			}
		}
		items = append(items, map[string]string{"id": ids[i]})
	}
	var res struct {
		Calendars map[string]struct {
			Busy []struct {
				Start string `json:"start"`
				End   string `json:"end"`
			} `json:"busy"`
			Errors []struct {
				Reason string `json:"reason"`
			} `json:"errors"`
		} `json:"calendars"`
	}
	body := map[string]any{"timeMin": w.From.UTC().Format(time.RFC3339), "timeMax": w.To.UTC().Format(time.RFC3339), "items": items}
	if _, err := x.c.call(ctx, "reading free/busy", http.MethodPost, "/freeBusy", nil, body, nil, &res); err != nil {
		return nil, err
	}
	out := []calendar.FreeBusy{}
	for i, who := range whos {
		fb := calendar.FreeBusy{Who: who, Start: w.From.UTC().Format(time.RFC3339), End: w.To.UTC().Format(time.RFC3339), Busy: []calendar.Busy{}}
		r, ok := res.Calendars[ids[i]]
		switch {
		case !ok:
			fb.Error = "Google gave nothing for " + who
		case len(r.Errors) > 0:
			fb.Error = "Google knows no free/busy for " + who + ": " + r.Errors[0].Reason
		}
		for _, b := range r.Busy {
			fb.Busy = append(fb.Busy, calendar.Busy{Start: utc(b.Start), End: utc(b.End), Type: "busy"})
		}
		out = append(out, fb)
	}
	return json.Marshal(map[string]any{"freeBusy": out})
}

func utc(s string) string {
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.UTC().Format(time.RFC3339)
	}
	return s
}

// expiration reads a channel's expiration, milliseconds since the epoch
// as a string.
func expiration(ms string) time.Time {
	n, err := strconv.ParseInt(ms, 10, 64)
	if err != nil || n <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(n).UTC()
}
