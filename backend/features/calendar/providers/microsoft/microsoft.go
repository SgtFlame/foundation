// Package microsoft is the calendar.microsoft connector type (forge 28k):
// calendar.events@1 on Microsoft Graph (v1.0) for a Microsoft 365 or
// Outlook.com account, signed in with Microsoft through the connection's
// OAuth sign-in.
//
//   - Calendars: /me/calendars; ids are Graph's, the default calendar is
//     primary, and its owner's address is the account's own attendee
//     entry.
//   - event.list: a window is a round of /calendarView/delta, which gives
//     occurrences rather than series, so the type folds them back: each
//     series' master is read (its rule, from Graph's patternedRecurrence,
//     and its cancelled occurrences as EXDATEs) and listed once, beside
//     its exceptions; its cursor is the round's deltaLink with the series
//     it saw. A cursor is the next round from that link; Graph's 410 or
//     syncStateNotFound is cursor_expired.
//   - event.create: with transactionId made from our key, Graph's own
//     idempotency for events; an exception is the occurrence written in
//     place, found among the series' instances by its original start.
//   - event.update and event.delete: with If-Match (412 is conflict);
//     event.respond is accept, tentativelyAccept or decline.
//   - freeBusy: a calendar's from its calendarView, a person's from
//     getSchedule.
//   - Push (push.go): a Registrar making a change notification
//     subscription per calendar (answering Graph's validation through the
//     hook's Challenger), renewed in place before its three days end, and
//     a Receiver checking clientState.
package microsoft

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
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
const TypeID = "calendar.microsoft"

// BaseURL is Microsoft Graph's.
const BaseURL = "https://graph.microsoft.com/v1.0"

// SettingsSchema is calendar.microsoft's settings: nothing but the
// sign-in.
const SettingsSchema = `{"type":"object","properties":{}}`

// Prefer is what every read asks of Graph: UTC times and text bodies.
const Prefer = `outlook.timezone="UTC", outlook.body-content-type="text"`

// selectFields are an event's fields as the type reads them;
// cancelledOccurrences comes only when asked for.
const selectFields = "id,subject,body,start,end,isAllDay,isCancelled,isOrganizer,showAs,location,organizer,attendees,responseStatus," +
	"recurrence,type,seriesMasterId,originalStart,originalStartTimeZone,originalEndTimeZone,iCalUId,webLink,onlineMeeting," +
	"lastModifiedDateTime,transactionId,cancelledOccurrences"

// Type is calendar.microsoft.
func Type() connectors.Type {
	return connectors.Type{
		ID: TypeID, Contracts: []string{calendar.EventsRef}, Source: connectors.SourceBuiltin, Settings: json.RawMessage(SettingsSchema),
		Receives: "graph-client-state",
		OAuth:    &connectors.OAuth{Provider: oauthproviders.Microsoft, Scopes: []string{oauthproviders.MicrosoftCalendars}},
		Meta: connectors.Meta{Title: "Microsoft 365 calendar", Description: "The calendars of a Microsoft 365 or Outlook.com account through Microsoft Graph, signed in with Microsoft: implements calendar.events@1 with the account's calendars, events by window (a series once with its rule, folded from Graph's occurrences) or by delta link, keyed creates, etag-checked updates and deletes, answering invitations as the account and free/busy. Changes are pushed by Graph to the connection's hook, so a trigger on eventChanged hears of them within seconds once the deployment has a public URL.", Tags: []string{"calendar", "microsoft", "outlook", "office365"}},
	}
}

// Settings are what a connection resolves to: the access token the
// sign-in gave, and the subscriptions' clientState once registered.
type Settings struct {
	AccessToken string `json:"accessToken"`
	ExpiresAt   string `json:"expiresAt"`
	HookSecret  string `json:"hookSecret"`
}

// Options are for tests: HTTP the client, Base Graph's address (BaseURL
// when empty), Now the clock, SubscriptionTTL how long a subscription is
// asked to last (DefaultSubscriptionTTL when zero), PageSize Graph's page
// size for deltas.
type Options struct {
	HTTP            *http.Client
	Base            string
	Now             func() time.Time
	SubscriptionTTL time.Duration
	PageSize        int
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

// Impl is the adapter implementation: calls, the subscriptions'
// Registrar, Graph's validation and the notifications' Receiver.
func Impl(o Options) adapter.Impl {
	return adapter.Impl{Type: TypeID,
		Open: func(ctx adapter.Context, conn adapter.Connection) (adapter.Session, error) {
			return open(conn, o)
		},
		Register:  registrar{o},
		Receive:   receiver{},
		Challenge: receiver{},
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
		return nil, providers.Errorf(connectors.CodeAuth, "the connection is not signed in to Microsoft: sign in on its form")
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
	cals map[string]Calendar // by id
	def  string              // the default calendar's id
	self string              // the account's address
}

func (x *Session) Close() error { return nil }

// client speaks Graph's JSON with the access token.
type client struct {
	base  string
	token string
	hc    *http.Client
}

// maxBody caps one answer read.
const maxBody = 16 << 20

// graphError is Graph's error body.
type graphError struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// answer is a response read whole.
type answer struct {
	status int
	header http.Header
	body   []byte
}

func (a answer) code() string {
	var e graphError
	_ = json.Unmarshal(a.body, &e)
	return e.Error.Code
}

// fail turns a refused answer into a connector error, with Graph's error
// code and any Retry-After in its message.
func (a answer) fail(what string) error {
	var e graphError
	_ = json.Unmarshal(a.body, &e)
	detail := e.Error.Message
	if e.Error.Code != "" {
		detail += " (" + e.Error.Code + ")"
	}
	if ra := a.header.Get("Retry-After"); ra != "" && (a.status == http.StatusTooManyRequests || a.status == http.StatusServiceUnavailable) {
		detail += "; retry after " + ra + "s"
	}
	return providers.Status(a.status, what, detail)
}

// link checks that a link Graph gave (nextLink, deltaLink) is Graph's:
// the token is sent only there.
func (c *client) link(raw string) (string, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" {
		return "", false
	}
	return raw, strings.HasPrefix(raw, c.base+"/")
}

// do sends a request to path (a path under base, or a link Graph gave)
// and reads the answer; it fails only when Graph cannot be reached.
func (c *client) do(ctx adapter.Context, what, method, path string, q url.Values, body any, h map[string]string) (answer, error) {
	u := path
	if !strings.HasPrefix(path, "http") {
		u = c.base + path
	}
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
	if method == http.MethodGet {
		req.Header.Set("Prefer", Prefer)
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
			return a, providers.Errorf(connectors.CodeUnavailable, "%s: Graph's answer is not readable: %v", what, err)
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

func calPath(cal string) string { return "/me/calendars/" + url.PathEscape(cal) }

func eventPath(cal, id string) string { return calPath(cal) + "/events/" + url.PathEscape(id) }

// page is one page of a Graph collection.
type page[T any] struct {
	Value     []T    `json:"value"`
	NextLink  string `json:"@odata.nextLink"`
	DeltaLink string `json:"@odata.deltaLink"`
}

// pages reads a collection to its last page, giving the deltaLink of a
// delta round.
func pages[T any](ctx adapter.Context, c *client, what, path string, q url.Values, h map[string]string, each func([]T)) (string, answer, error) {
	for {
		var p page[T]
		a, err := c.call(ctx, what, http.MethodGet, path, q, nil, h, &p)
		if err != nil {
			return "", a, err
		}
		each(p.Value)
		if p.NextLink == "" {
			if p.DeltaLink != "" {
				if _, ok := c.link(p.DeltaLink); !ok {
					return "", a, providers.Errorf(connectors.CodeUnavailable, "%s: Graph's delta link is not Graph's", what)
				}
			}
			return p.DeltaLink, a, nil
		}
		next, ok := c.link(p.NextLink)
		if !ok {
			return "", a, providers.Errorf(connectors.CodeUnavailable, "%s: Graph's next link is not Graph's", what)
		}
		path, q = next, nil
	}
}

// calendars lists the account's calendars, kept for the session.
func (x *Session) calendars(ctx adapter.Context) ([]Calendar, error) {
	var out []Calendar
	if _, _, err := pages(ctx, x.c, "listing the calendars", "/me/calendars", url.Values{"$top": {"100"}}, nil, func(cs []Calendar) {
		out = append(out, cs...)
	}); err != nil {
		return nil, err
	}
	m := map[string]Calendar{}
	def, self := "", ""
	for _, c := range out {
		m[c.ID] = c
		if c.IsDefaultCalendar {
			def = c.ID
			if c.Owner != nil {
				self = c.Owner.Address
			}
		}
	}
	x.mu.Lock()
	x.cals, x.def = m, def
	if self != "" {
		x.self = self
	}
	x.mu.Unlock()
	return out, nil
}

// calendar finds a calendar by id ("" or primary is the default one).
func (x *Session) calendar(ctx adapter.Context, id string) (Calendar, error) {
	find := func() (Calendar, bool) {
		x.mu.Lock()
		defer x.mu.Unlock()
		if id == "" || id == "primary" {
			c, ok := x.cals[x.def]
			return c, ok && x.def != ""
		}
		c, ok := x.cals[id]
		return c, ok
	}
	if c, ok := find(); ok {
		return c, nil
	}
	if _, err := x.calendars(ctx); err != nil {
		return Calendar{}, err
	}
	if c, ok := find(); ok {
		return c, nil
	}
	return Calendar{}, providers.Errorf(connectors.CodeNotFound, "the account has no calendar %q", id)
}

// selfAddress is the account's own address.
func (x *Session) selfAddress(ctx adapter.Context) string {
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
		var c Calendar
		if _, err := x.c.call(ctx, "reading the default calendar", http.MethodGet, "/me/calendar", nil, nil, nil, &c); err != nil {
			return nil, err
		}
		if c.Owner != nil && c.Owner.Address != "" {
			x.mu.Lock()
			x.self = c.Owner.Address
			x.mu.Unlock()
		}
		return json.Marshal(map[string]bool{"ok": true})
	case "calendar.list":
		cals, err := x.calendars(ctx)
		if err != nil {
			return nil, err
		}
		self := x.selfAddress(ctx)
		out := []calendar.Calendar{}
		for _, c := range cals {
			out = append(out, toCalendar(c, self))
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
		m, err := x.get(ctx, c, a.ID)
		if err != nil {
			return nil, err
		}
		return x.marshal(m, c)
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
	return nil, providers.Errorf(connectors.CodeNotSupported, "calendar.microsoft has no operation %q", op)
}

func (x *Session) marshal(m Event, c Calendar) (json.RawMessage, error) {
	ev, err := toEvent(m, c.ID)
	if err != nil {
		return nil, providers.Errorf(connectors.CodeUnavailable, "%v", err)
	}
	return json.Marshal(ev)
}

// get reads one event with every field the type maps.
func (x *Session) get(ctx adapter.Context, c Calendar, id string) (Event, error) {
	var m Event
	_, err := x.c.call(ctx, "reading the event", http.MethodGet, eventPath(c.ID, id), url.Values{"$select": {selectFields}}, nil, nil, &m)
	return m, err
}

// TransactionID is the transactionId made from our key: Graph returns
// the event an earlier create with it made rather than making another.
func TransactionID(key string) string {
	sum := sha256.Sum256([]byte(key))
	return "axiom-" + hex.EncodeToString(sum[:16])
}

func (x *Session) create(ctx adapter.Context, c Calendar, key string, ev calendar.Event) (json.RawMessage, error) {
	if err := providers.Valid(ev); err != nil {
		return nil, err
	}
	m, err := fromEvent(ev)
	if err != nil {
		return nil, providers.Errorf(connectors.CodeInvalid, "%v", err)
	}
	if ev.SeriesID != "" {
		return x.exception(ctx, c, ev, m)
	}
	m.TransactionID = TransactionID(key)
	var got Event
	if _, err := x.c.call(ctx, "creating the event", http.MethodPost, calPath(c.ID)+"/events", nil, m, nil, &got); err != nil {
		return nil, err
	}
	if ev.Recurrence != nil && len(ev.Recurrence.ExDate) > 0 {
		if err := x.cancel(ctx, c, got.ID, ev.Recurrence.ExDate); err != nil {
			return nil, err
		}
	}
	got, err = x.get(ctx, c, got.ID)
	if err != nil {
		return nil, err
	}
	return x.marshal(got, c)
}

// instance finds a series' occurrence or exception by its original start
// (the contract's recurrence id).
func (x *Session) instance(ctx adapter.Context, c Calendar, series, rid string) (Event, error) {
	at, err := ridInstant(rid)
	if err != nil {
		return Event{}, providers.Errorf(connectors.CodeInvalid, "the recurrence id %q is not a date or time", rid)
	}
	q := url.Values{"startDateTime": {at.Add(-24 * time.Hour).Format(time.RFC3339)}, "endDateTime": {at.Add(48 * time.Hour).Format(time.RFC3339)},
		"$select": {"id,type,seriesMasterId,originalStart,isAllDay,isCancelled"}}
	var found *Event
	if _, _, err := pages(ctx, x.c, "finding the occurrence", eventPath(c.ID, series)+"/instances", q, nil, func(ms []Event) {
		for i := range ms {
			if recurrenceID(ms[i].OriginalStart, ms[i].IsAllDay) == rid {
				found = &ms[i]
			}
		}
	}); err != nil {
		return Event{}, err
	}
	if found == nil {
		return Event{}, providers.Errorf(connectors.CodeNotFound, "series %s has no occurrence at %s", series, rid)
	}
	return *found, nil
}

func ridInstant(rid string) (time.Time, error) {
	if len(rid) == 10 {
		return time.Parse("2006-01-02", rid)
	}
	return time.Parse(time.RFC3339, rid)
}

// exception writes an occurrence in place (a cancelled one is deleted,
// which is how Graph cancels an occurrence).
func (x *Session) exception(ctx adapter.Context, c Calendar, ev calendar.Event, m Event) (json.RawMessage, error) {
	if ev.RecurrenceID == "" {
		return nil, providers.Errorf(connectors.CodeInvalid, "an exception needs its recurrenceId")
	}
	inst, err := x.instance(ctx, c, ev.SeriesID, ev.RecurrenceID)
	if err != nil {
		return nil, err
	}
	if ev.Status == calendar.StatusCancelled {
		a, err := x.c.do(ctx, "cancelling the occurrence", http.MethodDelete, eventPath(c.ID, inst.ID), nil, nil, nil)
		if err != nil {
			return nil, err
		}
		if a.status/100 != 2 && a.status != http.StatusNotFound {
			return nil, a.fail("cancelling the occurrence")
		}
		out := ev
		out.ID, out.Calendar = inst.ID, c.ID
		return json.Marshal(out)
	}
	m.Recurrence = nil
	var got Event
	if _, err := x.c.call(ctx, "saving the exception", http.MethodPatch, eventPath(c.ID, inst.ID), nil, m, nil, &got); err != nil {
		return nil, err
	}
	if got, err = x.get(ctx, c, inst.ID); err != nil {
		return nil, err
	}
	return x.marshal(got, c)
}

// cancel deletes a series' occurrences at the given dates (the EXDATEs
// Graph cannot hold on the series itself); one gone already is fine.
func (x *Session) cancel(ctx adapter.Context, c Calendar, series string, dates []string) error {
	for _, d := range dates {
		inst, err := x.instance(ctx, c, series, d)
		if codeOf(err) == connectors.CodeNotFound {
			continue
		}
		if err != nil {
			return err
		}
		a, err := x.c.do(ctx, "cancelling an occurrence", http.MethodDelete, eventPath(c.ID, inst.ID), nil, nil, nil)
		if err != nil {
			return err
		}
		if a.status/100 != 2 && a.status != http.StatusNotFound {
			return a.fail("cancelling an occurrence")
		}
	}
	return nil
}

func (x *Session) update(ctx adapter.Context, c Calendar, id, etag string, set json.RawMessage) (json.RawMessage, error) {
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
	before, err := toEvent(cur, c.ID)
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
	m, err := fromEvent(ev)
	if err != nil {
		return nil, providers.Errorf(connectors.CodeInvalid, "%v", err)
	}
	if cur.Type == "occurrence" || cur.Type == "exception" {
		m.Recurrence = nil
	}
	if etag == "" {
		etag = cur.Etag
	}
	if _, err := x.c.call(ctx, "saving the event", http.MethodPatch, eventPath(c.ID, id), nil, m, map[string]string{"If-Match": etag}, nil); err != nil {
		return nil, err
	}
	if cur.Type == "seriesMaster" && ev.Recurrence != nil {
		had := map[string]bool{}
		if before.Recurrence != nil {
			for _, d := range before.Recurrence.ExDate {
				had[d] = true
			}
		}
		var added []string
		for _, d := range ev.Recurrence.ExDate {
			if !had[d] {
				added = append(added, d)
			}
		}
		if err := x.cancel(ctx, c, id, added); err != nil {
			return nil, err
		}
	}
	got, err := x.get(ctx, c, id)
	if err != nil {
		return nil, err
	}
	return x.marshal(got, c)
}

func (x *Session) remove(ctx adapter.Context, c Calendar, id, etag string) (json.RawMessage, error) {
	gone := func() (json.RawMessage, error) { return json.Marshal(map[string]bool{"deleted": false}) }
	cur, err := x.get(ctx, c, id)
	switch {
	case codeOf(err) == connectors.CodeNotFound:
		return gone()
	case err != nil:
		return nil, err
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
	case a.status == http.StatusNotFound:
		return gone()
	case a.status/100 != 2:
		return nil, a.fail("deleting the event")
	}
	return json.Marshal(map[string]bool{"deleted": true})
}

var answerActions = map[string]string{calendar.Accepted: "accept", calendar.Tentative: "tentativelyAccept", calendar.Declined: "decline"}

func (x *Session) respond(ctx adapter.Context, c Calendar, id, answer, comment string) (json.RawMessage, error) {
	action, ok := answerActions[answer]
	if !ok {
		return nil, providers.Errorf(connectors.CodeInvalid, "answer is accepted, tentative or declined, not %q", answer)
	}
	cur, err := x.get(ctx, c, id)
	if err != nil {
		return nil, err
	}
	if cur.IsOrganizer {
		return nil, providers.Errorf(connectors.CodeInvalid, "the account organizes %q, so it has no invitation to answer", cur.Subject)
	}
	if _, err := x.c.call(ctx, "answering the invitation", http.MethodPost, eventPath(c.ID, id)+"/"+action, nil,
		map[string]any{"comment": comment, "sendResponse": true}, nil, nil); err != nil {
		return nil, err
	}
	got, err := x.get(ctx, c, id)
	if err != nil {
		return nil, err
	}
	ev, err := toEvent(got, c.ID)
	if err != nil {
		return nil, providers.Errorf(connectors.CodeUnavailable, "%v", err)
	}
	// Graph keeps the account's answer in responseStatus; its own line in
	// attendees is shown with it.
	self := x.selfAddress(ctx)
	for i := range ev.Attendees {
		if strings.EqualFold(ev.Attendees[i].Email, self) && got.ResponseStatus != nil {
			if r, ok := responses[got.ResponseStatus.Response]; ok {
				ev.Attendees[i].Response = r
			}
			if comment != "" {
				ev.Attendees[i].Comment = comment
			}
		}
	}
	return json.Marshal(ev)
}

// cursor is what event.list's cursor holds: Graph's deltaLink, and the
// etags of the series masters seen, so a later round can tell that a
// series it saw was deleted or changed (a calendar view's delta reports
// occurrences, never the master itself).
type cursor struct {
	Delta  string            `json:"d"`
	Series map[string]string `json:"s,omitempty"`
}

const cursorPrefix = "ms1."

func (c cursor) encode() string {
	raw, _ := json.Marshal(c)
	return cursorPrefix + base64.RawURLEncoding.EncodeToString(raw)
}

func decodeCursor(s string) (cursor, error) {
	var c cursor
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(s, cursorPrefix))
	if !strings.HasPrefix(s, cursorPrefix) || err != nil || json.Unmarshal(raw, &c) != nil || c.Delta == "" {
		return c, providers.Errorf(connectors.CodeInvalid, "the cursor is not one calendar.microsoft gave")
	}
	return c, nil
}

// expired tells whether a delta's refusal means its link is too old.
func expired(a answer) bool {
	switch strings.ToLower(a.code()) {
	case "syncstatenotfound", "resyncrequired", "syncstateinvalid":
		return true
	}
	return a.status == http.StatusGone
}

func (x *Session) list(ctx adapter.Context, c Calendar, win *providers.Window, cur string) (json.RawMessage, error) {
	var (
		start string
		q     url.Values
		known = map[string]string{}
	)
	if cur != "" {
		k, err := decodeCursor(cur)
		if err != nil {
			return nil, err
		}
		link, ok := x.c.link(k.Delta)
		if !ok {
			return nil, providers.Errorf(connectors.CodeInvalid, "the cursor's link is not Graph's")
		}
		start = link
		for id, etag := range k.Series {
			known[id] = etag
		}
	} else {
		if win == nil {
			return nil, providers.Errorf(connectors.CodeInvalid, "give a window or a cursor")
		}
		w, err := win.Parse()
		if err != nil {
			return nil, err
		}
		start = calPath(c.ID) + "/calendarView/delta"
		q = url.Values{"startDateTime": {w.From.UTC().Format(time.RFC3339)}, "endDateTime": {w.To.UTC().Format(time.RFC3339)}}
	}
	h := map[string]string{}
	if x.o.PageSize > 0 {
		h["Prefer"] = Prefer + ", odata.maxpagesize=" + strconv.Itoa(x.o.PageSize)
	}
	var items []Event
	delta, a, err := pages(ctx, x.c, "listing changes", start, q, h, func(ms []Event) { items = append(items, ms...) })
	if err != nil {
		if expired(a) {
			return nil, providers.Errorf(connectors.CodeInvalid, "%s: Graph's delta link is too old; list the window again", calendar.CodeCursorExpired)
		}
		return nil, err
	}
	if delta == "" {
		return nil, providers.Errorf(connectors.CodeUnavailable, "listing changes: Graph gave no delta link")
	}
	// Fold occurrences back into their series.
	var singles, exceptions []calendar.Event
	removed := []string{}
	touched := map[string]bool{}
	for _, m := range items {
		switch {
		case m.Removed != nil:
			removed = append(removed, m.ID)
		case m.Type == "seriesMaster":
			touched[m.ID] = true
		case m.Type == "occurrence":
			touched[m.SeriesMasterID] = true
		case m.Type == "exception":
			touched[m.SeriesMasterID] = true
			ev, err := toEvent(m, c.ID)
			if err != nil {
				ctx.Log.Warn(ctx, "an exception could not be read: %v", err)
				continue
			}
			exceptions = append(exceptions, ev)
		default:
			ev, err := toEvent(m, c.ID)
			if err != nil {
				ctx.Log.Warn(ctx, "an event could not be read: %v", err)
				continue
			}
			singles = append(singles, ev)
		}
	}
	if len(removed) > 0 { // a deleted occurrence or series shows only as its occurrences' ids
		for id := range known {
			touched[id] = true
		}
	}
	ids := make([]string, 0, len(touched))
	for id := range touched {
		if id != "" {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	masters := []calendar.Event{}
	gone := map[string]bool{}
	for _, id := range ids {
		m, err := x.get(ctx, c, id)
		if codeOf(err) == connectors.CodeNotFound {
			gone[id] = true
			if _, ok := known[id]; ok {
				removed = append(removed, id)
				delete(known, id)
			}
			continue
		}
		if err != nil {
			return nil, err
		}
		if cur != "" && known[id] == m.Etag {
			continue // unchanged: an occurrence moved, which its exception says
		}
		ev, err := toEvent(m, c.ID)
		if err != nil {
			ctx.Log.Warn(ctx, "a series could not be read: %v", err)
			continue
		}
		known[id] = m.Etag
		masters = append(masters, ev)
	}
	events := append(masters, singles...)
	for _, e := range exceptions {
		if !gone[e.SeriesID] {
			events = append(events, e)
		}
	}
	next := cursor{Delta: delta, Series: known}
	return json.Marshal(map[string]any{"events": events, "removed": removed, "cursor": next.encode()})
}

func (x *Session) freeBusy(ctx adapter.Context, cals, people []string, win *providers.Window) (json.RawMessage, error) {
	if win == nil {
		return nil, providers.Errorf(connectors.CodeInvalid, "give a window")
	}
	w, err := win.Parse()
	if err != nil {
		return nil, err
	}
	from, to := w.From.UTC().Format(time.RFC3339), w.To.UTC().Format(time.RFC3339)
	out := []calendar.FreeBusy{}
	self := x.selfAddress(ctx)
	for _, id := range cals {
		fb := calendar.FreeBusy{Who: id, Start: from, End: to, Busy: []calendar.Busy{}}
		c, err := x.calendar(ctx, id)
		if err != nil {
			fb.Error = "the account has no calendar " + id
			out = append(out, fb)
			continue
		}
		var evs []calendar.Event
		q := url.Values{"startDateTime": {from}, "endDateTime": {to}, "$top": {"500"},
			"$select": {"id,start,end,isAllDay,isCancelled,showAs,attendees,responseStatus,type,seriesMasterId,originalStart,originalStartTimeZone"}}
		if _, _, err := pages(ctx, x.c, "reading the calendar's time", calPath(c.ID)+"/calendarView", q, nil, func(ms []Event) {
			for _, m := range ms {
				if m.ShowAs == "free" || m.IsCancelled {
					continue
				}
				m.Subject = "busy"
				if ev, err := toEvent(m, c.ID); err == nil {
					ev.SeriesID, ev.RecurrenceID = "", ""
					evs = append(evs, ev)
				}
			}
		}); err != nil {
			return nil, err
		}
		fb.Busy = providers.Busy(evs, self, w)
		out = append(out, fb)
	}
	if len(people) > 0 {
		body := map[string]any{"schedules": people, "startTime": DateTimeZone{DateTime: w.From.UTC().Format(localLayout), TimeZone: "UTC"},
			"endTime": DateTimeZone{DateTime: w.To.UTC().Format(localLayout), TimeZone: "UTC"}, "availabilityViewInterval": 30}
		var res struct {
			Value []struct {
				ScheduleID    string `json:"scheduleId"`
				ScheduleItems []struct {
					Status string       `json:"status"`
					Start  DateTimeZone `json:"start"`
					End    DateTimeZone `json:"end"`
				} `json:"scheduleItems"`
				Error *struct {
					Message      string `json:"message"`
					ResponseCode string `json:"responseCode"`
				} `json:"error"`
			} `json:"value"`
		}
		if _, err := x.c.call(ctx, "reading free/busy", http.MethodPost, "/me/calendar/getSchedule", nil, body, map[string]string{"Prefer": Prefer}, &res); err != nil {
			return nil, err
		}
		for _, who := range people {
			fb := calendar.FreeBusy{Who: who, Start: from, End: to, Busy: []calendar.Busy{}, Error: "Microsoft gave nothing for " + who}
			for _, v := range res.Value {
				if !strings.EqualFold(v.ScheduleID, who) {
					continue
				}
				fb.Error = ""
				if v.Error != nil {
					fb.Error = "Microsoft knows no free/busy for " + who + ": " + v.Error.ResponseCode
				}
				for _, it := range v.ScheduleItems {
					typ := map[string]string{"busy": "busy", "tentative": "tentative", "oof": "unavailable", "workingElsewhere": "busy"}[it.Status]
					if typ == "" {
						continue
					}
					s, err1 := parseUTC(&it.Start)
					e, err2 := parseUTC(&it.End)
					if err1 != nil || err2 != nil {
						continue
					}
					fb.Busy = append(fb.Busy, calendar.Busy{Start: s.UTC().Format(time.RFC3339), End: e.UTC().Format(time.RFC3339), Type: typ})
				}
			}
			out = append(out, fb)
		}
	}
	return json.Marshal(map[string]any{"freeBusy": out})
}
