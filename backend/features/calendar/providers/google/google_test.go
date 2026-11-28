package google_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/calendar"
	"github.com/SgtFlame/foundation/backend/features/calendar/contracttest"
	"github.com/SgtFlame/foundation/backend/features/calendar/providers/google"
	"github.com/SgtFlame/foundation/backend/features/calendar/providers/google/googletest"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/infra/providers/cassette"
	"github.com/SgtFlame/foundation/backend/features/logging"
)

const self = "ana@example.test"

func ctxFor(op string) adapter.Context {
	return adapter.Context{Context: context.Background(), Contract: calendar.EventsRef, Operation: op, Connection: "c1", Log: logging.In("google-test"),
		Args: features.ServiceArgs{Ctx: context.Background(), Principal: features.Principal{TenantID: 1}}}
}

func conn(token, hookSecret string) adapter.Connection {
	st := map[string]string{"accessToken": token, "expiresAt": time.Now().Add(time.Hour).UTC().Format(time.RFC3339)}
	if hookSecret != "" {
		st["hookSecret"] = hookSecret
	}
	raw, _ := json.Marshal(st)
	return adapter.Connection{ID: "c1", Type: google.TypeID, Tenant: 1, Settings: raw}
}

func server(o googletest.Options) (*googletest.Server, *httptest.Server) {
	s := googletest.New(o)
	return s, httptest.NewServer(s)
}

func open(t *testing.T, srv *httptest.Server, token string) contracttest.Caller {
	t.Helper()
	s, err := google.Impl(google.Options{Base: srv.URL}).Open(ctxFor(""), conn(token, ""))
	if err != nil {
		t.Fatal(err)
	}
	return func(op string, args any) (json.RawMessage, error) {
		raw, _ := json.Marshal(args)
		return s.Call(ctxFor(op), op, raw)
	}
}

func code(err error) string {
	if e := connectors.AsError(err); e != nil {
		return e.Code
	}
	return ""
}

func TestContract(t *testing.T) {
	s, srv := server(googletest.Options{PageSize: 3}) // small pages, so every list pages
	defer srv.Close()
	contracttest.Run(t, open(t, srv, "token-1"), contracttest.Options{Self: self, Expire: func() error { s.Expire(); return nil }})
}

// The type passes Foundation's metadata check.
func TestTypeChecks(t *testing.T) {
	if p := connectors.CheckType(google.Type(), func(ref string) (connectors.Contract, bool) {
		return calendar.EventsContract(), ref == calendar.EventsRef
	}); len(p) > 0 {
		t.Fatalf("problems: %v", p)
	}
	if id := google.EventID("rec-123"); len(id) != 32 || strings.Trim(id, "0123456789abcdefghijklmnopqrstuv") != "" || id != google.EventID("rec-123") {
		t.Fatalf("event id %q", id)
	}
}

type listed struct {
	Events  []calendar.Event `json:"events"`
	Removed []string         `json:"removed"`
	Cursor  string           `json:"cursor"`
}

func must[T any](t *testing.T, call contracttest.Caller, op string, args any) T {
	t.Helper()
	raw, err := call(op, args)
	if err != nil {
		t.Fatalf("%s: %v", op, err)
	}
	var out T
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("%s: %v in %s", op, err, raw)
	}
	return out
}

var week = map[string]string{"from": "2026-11-30T00:00:00Z", "to": "2026-12-07T00:00:00Z"}

func TestCalendars(t *testing.T) {
	_, srv := server(googletest.Options{})
	defer srv.Close()
	call := open(t, srv, "token-1")
	cals := must[struct{ Calendars []calendar.Calendar }](t, call, "calendar.list", map[string]any{}).Calendars
	got := map[string]calendar.Calendar{}
	for _, c := range cals {
		got[c.ID] = c
	}
	if p := got[self]; !p.Primary || p.Access != "owner" || p.Zone != "Europe/London" || p.Color != "#9fe1e7" {
		t.Fatalf("primary = %+v", p)
	}
	if got["team@group.calendar.google.com"].Access != "writer" || got["mia@example.test"].Access != "freeBusy" || got["en.uk#holiday@group.v.calendar.google.com"].Access != "reader" {
		t.Fatalf("calendars = %+v", cals)
	}
	// A wrong token is auth; primary names the primary calendar.
	if _, err := open(t, srv, "stale")("check", map[string]any{}); code(err) != connectors.CodeAuth {
		t.Fatalf("a refused token = %v, want auth", err)
	}
	w := must[listed](t, call, "event.list", map[string]any{"calendar": "primary", "window": week})
	if w.Cursor == "" {
		t.Fatalf("primary's list = %+v", w)
	}
	if _, err := google.Impl(google.Options{Base: srv.URL}).Open(ctxFor(""), adapter.Connection{ID: "c1", Settings: json.RawMessage(`{}`)}); code(err) != connectors.CodeAuth {
		t.Fatalf("no sign-in = %v, want auth", err)
	}
}

// A series comes once with its rule; an occurrence moved is an exception
// with its recurrence id, one deleted a cancelled exception; changes come
// by sync token, a deleted event as removed; an expired token is
// cursor_expired and a window lists afresh.
func TestSeriesExceptionsAndSync(t *testing.T) {
	s, srv := server(googletest.Options{})
	defer srv.Close()
	call := open(t, srv, "token-1")
	first := must[listed](t, call, "event.list", map[string]any{"calendar": self, "window": week})
	series := must[calendar.Event](t, call, "event.create", map[string]any{"calendar": self, "key": "standup", "event": map[string]any{
		"title": "Standup", "start": map[string]string{"local": "2026-11-30T09:00:00", "zone": "Europe/London"}, "end": map[string]string{"local": "2026-11-30T09:15:00", "zone": "Europe/London"},
		"recurrence": map[string]any{"rrule": "FREQ=DAILY;COUNT=10", "exdate": []string{"2026-12-05T09:00:00Z"}}, "attendees": []map[string]any{{"email": self}, {"email": "mia@example.test"}}}})
	if series.ID != google.EventID("standup") || series.Recurrence == nil || series.Recurrence.RRule != "FREQ=DAILY;COUNT=10" || !slices.Equal(series.Recurrence.ExDate, []string{"2026-12-05T09:00:00Z"}) {
		t.Fatalf("series = %+v", series)
	}
	// Move Tuesday's occurrence by writing its instance.
	moved := must[calendar.Event](t, call, "event.create", map[string]any{"calendar": self, "key": "standup-tue", "event": map[string]any{
		"title": "Standup (late)", "seriesId": series.ID, "recurrenceId": "2026-12-01T09:00:00Z",
		"start": map[string]string{"local": "2026-12-01T10:00:00", "zone": "Europe/London"}, "end": map[string]string{"local": "2026-12-01T10:15:00", "zone": "Europe/London"}}})
	if moved.SeriesID != series.ID || moved.RecurrenceID != "2026-12-01T09:00:00Z" || moved.ID != series.ID+"_20261201T090000Z" || moved.Start.Local != "2026-12-01T10:00:00" {
		t.Fatalf("moved = %+v", moved)
	}
	// Delete Wednesday's.
	del := must[struct{ Deleted bool }](t, call, "event.delete", map[string]any{"calendar": self, "id": series.ID + "_20261202T090000Z"})
	if !del.Deleted {
		t.Fatal("deleting an occurrence deleted nothing")
	}
	w := must[listed](t, call, "event.list", map[string]any{"calendar": self, "window": week})
	byID := map[string]calendar.Event{}
	for _, e := range w.Events {
		byID[e.ID] = e
	}
	if len(w.Events) != 3 || w.Events[0].ID != series.ID {
		t.Fatalf("the window = %+v, want the master first, then its two exceptions", w.Events)
	}
	if c := byID[series.ID+"_20261202T090000Z"]; c.Status != calendar.StatusCancelled || c.RecurrenceID != "2026-12-02T09:00:00Z" || c.SeriesID != series.ID {
		t.Fatalf("the deleted occurrence = %+v", c)
	}
	// The cursor from before gives the three changes, then nothing.
	d := must[listed](t, call, "event.list", map[string]any{"calendar": self, "cursor": first.Cursor})
	if len(d.Events) != 3 || len(d.Removed) != 0 {
		t.Fatalf("the delta = %+v", d)
	}
	// Another client deletes the series: the delta reports it removed and
	// its exceptions cancelled.
	srvSeries := must[calendar.Event](t, call, "event.get", map[string]any{"calendar": self, "id": series.ID})
	if _, err := call("event.delete", map[string]any{"calendar": self, "id": series.ID, "etag": srvSeries.Etag}); err != nil {
		t.Fatal(err)
	}
	g := must[listed](t, call, "event.list", map[string]any{"calendar": self, "cursor": d.Cursor})
	if !slices.Contains(g.Removed, series.ID) {
		t.Fatalf("the delta after the series' delete = %+v", g)
	}
	if _, err := call("event.get", map[string]any{"calendar": self, "id": series.ID}); code(err) != connectors.CodeNotFound {
		t.Fatalf("a deleted series = %v, want notFound", err)
	}
	// An event made at the service by someone else, in another zone,
	// comes in its own zone, with its Meet link.
	s.Put(self, googletest.Event{Summary: "Review", Start: &googletest.Time{DateTime: "2026-12-03T15:00:00Z", TimeZone: "America/New_York"},
		End: &googletest.Time{DateTime: "2026-12-03T16:00:00Z", TimeZone: "America/New_York"}, HangoutLink: "https://meet.google.com/abc-defg-hij"})
	h := must[listed](t, call, "event.list", map[string]any{"calendar": self, "cursor": g.Cursor})
	if len(h.Events) != 1 || h.Events[0].Start.Local != "2026-12-03T10:00:00" || h.Events[0].Start.Zone != "America/New_York" || h.Events[0].VideoLink != "https://meet.google.com/abc-defg-hij" {
		t.Fatalf("the outside event = %+v", h.Events)
	}
	// 410 Gone is cursor_expired; a window afterwards works.
	s.Expire()
	if _, err := call("event.list", map[string]any{"calendar": self, "cursor": h.Cursor}); code(err) != connectors.CodeInvalid || !strings.Contains(err.Error(), calendar.CodeCursorExpired) {
		t.Fatalf("an expired token = %v", err)
	}
	if again := must[listed](t, call, "event.list", map[string]any{"calendar": self, "window": week}); again.Cursor == "" || len(again.Events) != 1 {
		t.Fatalf("the full sync after = %+v", again)
	}
}

// Respond changes only the account's entry; freeBusy answers calendars and
// people, with an error for one Google knows nothing of.
func TestRespondAndFreeBusy(t *testing.T) {
	s, srv := server(googletest.Options{})
	defer srv.Close()
	call := open(t, srv, "token-1")
	inv := s.Put(self, googletest.Event{Summary: "Board", Organizer: &googletest.Person{Email: "dana@example.com"},
		Start: &googletest.Time{DateTime: "2026-12-02T10:00:00Z"}, End: &googletest.Time{DateTime: "2026-12-02T11:00:00Z"},
		Attendees: []googletest.Attendee{{Email: "dana@example.com", Organizer: true, ResponseStatus: "accepted"}, {Email: self, ResponseStatus: "needsAction"}}})
	ans := must[calendar.Event](t, call, "event.respond", map[string]any{"calendar": self, "id": inv.ID, "answer": "tentative", "comment": "may be late"})
	for _, a := range ans.Attendees {
		switch a.Email {
		case self:
			if a.Response != calendar.Tentative || a.Comment != "may be late" {
				t.Fatalf("own answer = %+v", a)
			}
		default:
			if a.Response != calendar.Accepted {
				t.Fatalf("respond changed %+v", a)
			}
		}
	}
	fb := must[struct{ FreeBusy []calendar.FreeBusy }](t, call, "freeBusy", map[string]any{"calendars": []string{"primary"}, "people": []string{"nobody@example.org"}, "window": week}).FreeBusy
	if len(fb) != 2 || fb[0].Who != "primary" || len(fb[0].Busy) != 1 || fb[0].Busy[0].Start != "2026-12-02T10:00:00Z" || fb[1].Error == "" {
		t.Fatalf("freeBusy = %+v", fb)
	}
}

// Google's refusals as connector errors: a rate limit (403 or 429) is
// rateLimited, 401 auth, 412 conflict, 5xx unavailable.
func TestErrors(t *testing.T) {
	s, srv := server(googletest.Options{})
	defer srv.Close()
	call := open(t, srv, "token-1")
	for _, c := range []struct {
		status int
		reason string
		want   string
	}{
		{403, "rateLimitExceeded", connectors.CodeRateLimited},
		{403, "userRateLimitExceeded", connectors.CodeRateLimited},
		{429, "rateLimitExceeded", connectors.CodeRateLimited},
		{403, "forbidden", connectors.CodeAuth},
		{401, "authError", connectors.CodeAuth},
		{503, "backendError", connectors.CodeUnavailable},
	} {
		s.Fail(c.status, c.reason)
		if _, err := call("calendar.list", map[string]any{}); code(err) != c.want {
			t.Errorf("%d %s = %v, want %s", c.status, c.reason, err, c.want)
		}
	}
	ev := must[calendar.Event](t, call, "event.create", map[string]any{"calendar": self, "key": "e1", "event": map[string]any{"title": "One",
		"start": map[string]string{"local": "2026-12-01T10:00:00", "zone": "UTC"}, "end": map[string]string{"local": "2026-12-01T11:00:00", "zone": "UTC"}}})
	must[calendar.Event](t, call, "event.update", map[string]any{"calendar": self, "id": ev.ID, "set": map[string]any{"title": "Two"}})
	if _, err := call("event.delete", map[string]any{"calendar": self, "id": ev.ID, "etag": ev.Etag}); code(err) != connectors.CodeConflict {
		t.Fatalf("a stale delete = %v, want conflict", err)
	}
}

// The wire shapes of Google's answers, from cassettes written from the API
// reference (re-recorded against a real account after 2026-12-15): a 412
// on an update is conflict, a 410 on a sync token cursor_expired, a 403
// rate limit rateLimited.
func TestCassette(t *testing.T) {
	p := cassette.Replay(t, "testdata/errors.json")
	s, err := google.Impl(google.Options{Base: "https://www.googleapis.test/calendar/v3", HTTP: p.Client()}).Open(ctxFor(""), conn("ya29.test", ""))
	if err != nil {
		t.Fatal(err)
	}
	call := func(op string, args any) error {
		raw, _ := json.Marshal(args)
		_, err := s.Call(ctxFor(op), op, raw)
		return err
	}
	if err := call("event.update", map[string]any{"calendar": "ana@example.test", "id": "evt1", "etag": "\"3180000000000001\"", "set": map[string]any{"title": "Moved"}}); code(err) != connectors.CodeConflict {
		t.Fatalf("412 = %v", err)
	}
	if err := call("event.list", map[string]any{"calendar": "ana@example.test", "cursor": "CPDAlvWDx70CEPDAlvWDx70CGAU="}); code(err) != connectors.CodeInvalid || !strings.Contains(err.Error(), calendar.CodeCursorExpired) {
		t.Fatalf("410 = %v", err)
	}
	if err := call("event.get", map[string]any{"calendar": "ana@example.test", "id": "evt1"}); code(err) != connectors.CodeRateLimited {
		t.Fatalf("403 rate limit = %v", err)
	}
}

// Push: channels open on every calendar whose events the account may read
// and on the calendar list, under one token; a ping is eventChanged for
// its calendar once however often Google sends it, the first ping
// nothing; a wrong token is refused; renewing opens new channels and
// stops the old; unregistering stops them all.
func TestPush(t *testing.T) {
	s, srv := server(googletest.Options{})
	defer srv.Close()
	im := google.Impl(google.Options{Base: srv.URL, ChannelTTL: 3 * 24 * time.Hour})
	hook := "https://axiom.test/hooks/cx/hk1"
	reg, secret, err := im.Register.Register(ctxFor(""), conn("token-1", ""), hook, []string{"calendarsChanged", "eventChanged", "eventRemoved"})
	if err != nil {
		t.Fatal(err)
	}
	chans := s.Channels()
	if len(chans) != 4 || secret == "" { // the calendar list, primary, holidays, team; not mia's free/busy
		t.Fatalf("channels = %+v", chans)
	}
	for _, c := range chans {
		if c.Token != secret || c.Address != hook || c.Calendar == "mia@example.test" {
			t.Fatalf("channel = %+v", c)
		}
	}
	if d := time.Until(reg.ExpiresAt); d < 70*time.Hour || d > 73*time.Hour {
		t.Fatalf("the registration expires in %v, want its channels' three days", d)
	}
	signed := conn("token-1", secret)
	receive := func(h http.Header) ([]adapter.Event, error) {
		return im.Receive.Receive(ctxFor(""), signed, adapter.Callback{Method: http.MethodPost, Header: h, ReceivedAt: time.Now()})
	}
	var primary, list string
	for _, c := range chans {
		switch c.Calendar {
		case self:
			primary = c.ID
		case "":
			list = c.ID
		}
	}
	if evs, err := receive(s.Ping(primary, true)); err != nil || len(evs) != 0 {
		t.Fatalf("the sync ping = %v %v", evs, err)
	}
	ping := s.Ping(primary, false)
	evs, err := receive(ping)
	if err != nil || len(evs) != 1 || evs[0].Name != "eventChanged" || !strings.Contains(string(evs[0].Payload), `"calendar":"`+self+`"`) {
		t.Fatalf("a ping = %+v %v", evs, err)
	}
	again, _ := receive(ping)
	if len(again) != 1 || again[0].ID != evs[0].ID {
		t.Fatalf("the same ping again = %+v, want the same event id", again)
	}
	if evs, err := receive(s.Ping(list, false)); err != nil || len(evs) != 1 || evs[0].Name != "calendarsChanged" {
		t.Fatalf("a calendar list ping = %+v %v", evs, err)
	}
	forged := s.Ping(primary, false)
	forged.Set("X-Goog-Channel-Token", "guess")
	if _, err := receive(forged); code(err) != connectors.CodeAuth {
		t.Fatalf("a forged ping = %v", err)
	}
	// Renewal: new channels under the same token, the old ones stopped.
	next, changed, err := im.Register.Update(ctxFor(""), signed, reg, hook, []string{"eventChanged"})
	if err != nil || changed != "" {
		t.Fatalf("update: %v %q", err, changed)
	}
	now := s.Channels()
	if len(now) != 3 {
		t.Fatalf("after renewal: %+v", now)
	}
	for _, c := range now {
		if c.ID == primary || c.Token != secret {
			t.Fatalf("after renewal: %+v", c)
		}
	}
	// A renewal tried again with the old registration stops nothing more
	// and leaves at most two lots.
	if _, _, err := im.Register.Update(ctxFor(""), signed, reg, hook, []string{"eventChanged"}); err != nil {
		t.Fatal(err)
	}
	if n := len(s.Channels()); n != 6 {
		t.Fatalf("after a repeated renewal: %d channels", n)
	}
	if err := im.Register.Unregister(ctxFor(""), signed, next); err != nil {
		t.Fatal(err)
	}
	if n := len(s.Channels()); n != 3 {
		t.Fatalf("after unregister: %d channels, want the repeated renewal's three left to expire", n)
	}
	// A refused watch opens nothing.
	s.Fail(403, "forbidden")
	if _, _, err := im.Register.Register(ctxFor(""), conn("token-1", ""), hook, []string{"eventChanged"}); code(err) != connectors.CodeAuth {
		t.Fatalf("a refused watch = %v", err)
	}
}
