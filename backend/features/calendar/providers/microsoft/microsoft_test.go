package microsoft_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/calendar"
	"github.com/SgtFlame/foundation/backend/features/calendar/contracttest"
	"github.com/SgtFlame/foundation/backend/features/calendar/providers/microsoft"
	"github.com/SgtFlame/foundation/backend/features/calendar/providers/microsoft/graphtest"
	"github.com/SgtFlame/foundation/backend/features/calendar/when"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/infra/providers/cassette"
	"github.com/SgtFlame/foundation/backend/features/logging"
)

const self = "ana@example.test"

func ctxFor(op string) adapter.Context {
	return adapter.Context{Context: context.Background(), Contract: calendar.EventsRef, Operation: op, Connection: "c1", Log: logging.In("microsoft-test"),
		Args: features.ServiceArgs{Ctx: context.Background(), Principal: features.Principal{TenantID: 1}}}
}

func conn(token, hookSecret string) adapter.Connection {
	st := map[string]string{"accessToken": token, "expiresAt": time.Now().Add(time.Hour).UTC().Format(time.RFC3339)}
	if hookSecret != "" {
		st["hookSecret"] = hookSecret
	}
	raw, _ := json.Marshal(st)
	return adapter.Connection{ID: "c1", Type: microsoft.TypeID, Tenant: 1, Settings: raw}
}

func server(o graphtest.Options) (*graphtest.Server, *httptest.Server) {
	s := graphtest.New(o)
	return s, httptest.NewServer(s)
}

func open(t *testing.T, o microsoft.Options, token string) contracttest.Caller {
	t.Helper()
	s, err := microsoft.Impl(o).Open(ctxFor(""), conn(token, ""))
	if err != nil {
		t.Fatal(err)
	}
	return func(op string, args any) (json.RawMessage, error) {
		raw, _ := json.Marshal(args)
		return s.Call(ctxFor(op), op, raw)
	}
}

func b64(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }

func code(err error) string {
	if e := connectors.AsError(err); e != nil {
		return e.Code
	}
	return ""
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

func TestContract(t *testing.T) {
	s, srv := server(graphtest.Options{})
	defer srv.Close()
	// Graph makes the calendar's owner the organizer of what it creates,
	// so the suite's invitation step (an outside organizer) is TestRespond's.
	contracttest.Run(t, open(t, microsoft.Options{Base: srv.URL, PageSize: 2}, "token-1"), contracttest.Options{Expire: func() error { s.Expire(); return nil }})
}

// The type passes Foundation's metadata check.
func TestTypeChecks(t *testing.T) {
	if p := connectors.CheckType(microsoft.Type(), func(ref string) (connectors.Contract, bool) {
		return calendar.EventsContract(), ref == calendar.EventsRef
	}); len(p) > 0 {
		t.Fatalf("problems: %v", p)
	}
	if id := microsoft.TransactionID("rec-1"); id != microsoft.TransactionID("rec-1") || id == microsoft.TransactionID("rec-2") || len(id) > 64 {
		t.Fatalf("transaction id %q", id)
	}
}

// Rules Graph can hold go there and back; the rest are refused by name.
func TestRecurrencePatterns(t *testing.T) {
	start := when.Zoned{Local: "2026-11-02T09:00:00", Zone: "America/New_York"}
	for _, rule := range []string{
		"FREQ=DAILY",
		"FREQ=DAILY;INTERVAL=3;COUNT=10",
		"FREQ=WEEKLY;BYDAY=MO",
		"FREQ=WEEKLY;INTERVAL=2;BYDAY=MO,WE,FR;WKST=SU",
		"FREQ=MONTHLY;BYMONTHDAY=2",
		"FREQ=MONTHLY;BYDAY=MO;BYSETPOS=1",
		"FREQ=MONTHLY;INTERVAL=2;BYDAY=FR;BYSETPOS=-1",
		"FREQ=YEARLY;BYMONTH=11;BYMONTHDAY=2",
		"FREQ=YEARLY;BYMONTH=11;BYDAY=TH;BYSETPOS=4",
		"FREQ=WEEKLY;BYDAY=MO;UNTIL=20261231T235959Z",
	} {
		p, err := microsoft.ToPattern(rule, start, "Eastern Standard Time")
		if err != nil {
			t.Fatalf("%s: %v", rule, err)
		}
		back, err := microsoft.FromPattern(p, start)
		if err != nil {
			t.Fatalf("%s: back: %v", rule, err)
		}
		// The same occurrences, whatever the spelling.
		w := when.Window{From: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), To: time.Date(2028, 1, 1, 0, 0, 0, 0, time.UTC)}
		a, err1 := when.Expand(when.ExpandArgs{Start: start, Duration: time.Hour, Recurrence: when.Recurrence{RRule: rule}, Window: w})
		b, err2 := when.Expand(when.ExpandArgs{Start: start, Duration: time.Hour, Recurrence: when.Recurrence{RRule: back}, Window: w})
		if err1 != nil || err2 != nil || len(a) != len(b) {
			t.Fatalf("%s → %+v → %s: %d vs %d occurrences (%v %v)", rule, p, back, len(a), len(b), err1, err2)
		}
		for i := range a {
			if a[i].Start != b[i].Start {
				t.Fatalf("%s → %s: occurrence %d %s vs %s", rule, back, i, a[i].Start, b[i].Start)
			}
		}
	}
	// A shorthand nth weekday is read as Graph's index.
	if p, err := microsoft.ToPattern("FREQ=MONTHLY;BYDAY=2TU", start, "Eastern Standard Time"); err != nil || p.Pattern.Type != "relativeMonthly" || p.Pattern.Index != "second" {
		t.Fatalf("2TU: %+v %v", p, err)
	}
	if p, _ := microsoft.ToPattern("FREQ=WEEKLY;UNTIL=20261130T140000Z", start, "Eastern Standard Time"); p.Range.EndDate != "2026-11-30" || p.Range.StartDate != "2026-11-02" {
		t.Fatalf("until: %+v", p.Range)
	}
	for _, rule := range []string{"FREQ=HOURLY", "FREQ=MONTHLY;BYMONTHDAY=1,15", "FREQ=WEEKLY;BYHOUR=9", "FREQ=MONTHLY;BYDAY=5MO", "FREQ=DAILY;INTERVAL=2;BYDAY=MO,TU"} {
		if _, err := microsoft.ToPattern(rule, start, "UTC"); err == nil || !strings.Contains(err.Error(), "Graph") && !strings.Contains(err.Error(), "BYDAY") {
			t.Fatalf("%s was taken: %v", rule, err)
		}
	}
}

// A series comes from Graph as occurrences; the type lists it once with
// its rule, beside its exceptions, and a cancelled occurrence as an
// EXDATE. A delta after an occurrence or the series is deleted says so.
func TestSeriesFold(t *testing.T) {
	_, srv := server(graphtest.Options{})
	defer srv.Close()
	call := open(t, microsoft.Options{Base: srv.URL, PageSize: 3}, "token-1")
	window := map[string]string{"from": "2026-11-01T00:00:00Z", "to": "2026-12-01T00:00:00Z"}
	series := must[calendar.Event](t, call, "event.create", map[string]any{"key": "standup", "event": map[string]any{
		"title": "Standup", "start": map[string]string{"local": "2026-11-02T09:00:00", "zone": "Europe/London"},
		"end": map[string]string{"local": "2026-11-02T09:15:00", "zone": "Europe/London"}, "recurrence": map[string]any{"rrule": "FREQ=WEEKLY;BYDAY=MO,WE"},
		"attendees": []map[string]any{{"email": "mia@example.test"}}}})
	if series.Recurrence == nil || series.Recurrence.RRule != "FREQ=WEEKLY;BYDAY=MO,WE" || series.Start.Zone != "Europe/London" || series.Start.Local != "2026-11-02T09:00:00" {
		t.Fatalf("series: %+v %+v", series, series.Recurrence)
	}
	if series.Organizer == nil || series.Organizer.Email != self {
		t.Fatalf("organizer: %+v", series.Organizer)
	}
	first := must[listed](t, call, "event.list", map[string]any{"window": window})
	if len(first.Events) != 1 || first.Events[0].ID != series.ID || first.Events[0].Recurrence == nil {
		t.Fatalf("eight occurrences folded into %d events: %+v", len(first.Events), first.Events)
	}
	// One occurrence moved, one cancelled.
	moved := must[calendar.Event](t, call, "event.create", map[string]any{"key": "standup-moved", "event": map[string]any{
		"title": "Standup (late)", "seriesId": series.ID, "recurrenceId": "2026-11-04T09:00:00Z",
		"start": map[string]string{"local": "2026-11-04T10:00:00", "zone": "Europe/London"}, "end": map[string]string{"local": "2026-11-04T10:15:00", "zone": "Europe/London"}}})
	if moved.SeriesID != series.ID || moved.RecurrenceID != "2026-11-04T09:00:00Z" || moved.Start.Local != "2026-11-04T10:00:00" {
		t.Fatalf("exception: %+v", moved)
	}
	must[calendar.Event](t, call, "event.create", map[string]any{"key": "standup-off", "event": map[string]any{
		"title": "Standup", "seriesId": series.ID, "recurrenceId": "2026-11-09T09:00:00Z", "status": "cancelled",
		"start": map[string]string{"local": "2026-11-09T09:00:00", "zone": "Europe/London"}, "end": map[string]string{"local": "2026-11-09T09:15:00", "zone": "Europe/London"}}})
	delta := must[listed](t, call, "event.list", map[string]any{"cursor": first.Cursor})
	var master, exc *calendar.Event
	for i, e := range delta.Events {
		switch {
		case e.ID == series.ID:
			master = &delta.Events[i]
		case e.SeriesID == series.ID:
			exc = &delta.Events[i]
		}
	}
	if master == nil || exc == nil || exc.ID != moved.ID || len(master.Recurrence.ExDate) != 1 || master.Recurrence.ExDate[0] != "2026-11-09T09:00:00Z" {
		t.Fatalf("delta after an exception and a cancellation: %+v", delta)
	}
	// A window lists the same: the master with its EXDATE, then the exception.
	again := must[listed](t, call, "event.list", map[string]any{"window": window})
	if len(again.Events) != 2 || again.Events[0].ID != series.ID || again.Events[1].ID != moved.ID || len(again.Events[0].Recurrence.ExDate) != 1 {
		t.Fatalf("window: %+v", again.Events)
	}
	// Nothing new is nothing.
	none := must[listed](t, call, "event.list", map[string]any{"cursor": delta.Cursor})
	if len(none.Events) != 0 || len(none.Removed) != 0 {
		t.Fatalf("an empty delta: %+v", none)
	}
	// Deleting the series reports it removed, though Graph names only its
	// occurrences.
	if del := must[map[string]bool](t, call, "event.delete", map[string]any{"id": series.ID}); !del["deleted"] {
		t.Fatal("the series was not deleted")
	}
	gone := must[listed](t, call, "event.list", map[string]any{"cursor": none.Cursor})
	found := false
	for _, id := range gone.Removed {
		found = found || id == series.ID
	}
	if !found || len(gone.Events) != 0 {
		t.Fatalf("after deleting the series: %+v", gone)
	}
}

// Answering an invitation changes the account's answer alone; the account
// cannot answer what it organizes. Free/busy reads a calendar's own view
// and other people's schedules.
func TestRespondAndFreeBusy(t *testing.T) {
	s, srv := server(graphtest.Options{Schedules: map[string][]graphtest.ScheduleItem{"mia@example.test": {
		{Status: "busy", Start: graphtest.Time{DateTime: "2026-12-02T09:00:00.0000000", TimeZone: "UTC"}, End: graphtest.Time{DateTime: "2026-12-02T10:00:00.0000000", TimeZone: "UTC"}},
		{Status: "free", Start: graphtest.Time{DateTime: "2026-12-02T10:00:00.0000000", TimeZone: "UTC"}, End: graphtest.Time{DateTime: "2026-12-02T11:00:00.0000000", TimeZone: "UTC"}},
	}}})
	defer srv.Close()
	inv := s.Put("AAMkCal-ana", graphtest.Event{Subject: "Planning", Start: graphtest.Time{DateTime: "2026-12-02T14:00:00", TimeZone: "GMT Standard Time"},
		End: graphtest.Time{DateTime: "2026-12-02T15:00:00", TimeZone: "GMT Standard Time"}, Organizer: graphtest.Email{Name: "Dana", Address: "dana@example.test"},
		Attendees: []graphtest.Attendee{{Type: "required", Status: &graphtest.Status{Response: "none"}, EmailAddress: graphtest.Email{Address: self}},
			{Type: "optional", Status: &graphtest.Status{Response: "none"}, EmailAddress: graphtest.Email{Address: "mia@example.test"}}}})
	call := open(t, microsoft.Options{Base: srv.URL}, "token-1")
	got := must[calendar.Event](t, call, "event.respond", map[string]any{"id": inv.ID, "answer": "tentative", "comment": "maybe"})
	for _, a := range got.Attendees {
		switch a.Email {
		case self:
			if a.Response != calendar.Tentative {
				t.Fatalf("own answer %q", a.Response)
			}
		case "mia@example.test":
			if a.Response != calendar.NeedsAction || !a.Optional {
				t.Fatalf("mia: %+v", a)
			}
		}
	}
	if got.Start.Zone != "Europe/London" || got.Start.Local != "2026-12-02T14:00:00" {
		t.Fatalf("zone: %+v", got.Start)
	}
	own := must[calendar.Event](t, call, "event.create", map[string]any{"key": "mine", "event": map[string]any{"title": "Mine",
		"start": map[string]string{"local": "2026-12-02T16:00:00", "zone": "UTC"}, "end": map[string]string{"local": "2026-12-02T17:00:00", "zone": "UTC"}}})
	if _, err := call("event.respond", map[string]any{"id": own.ID, "answer": "accepted"}); code(err) != connectors.CodeInvalid {
		t.Fatalf("answering one's own event: %v", err)
	}
	if _, err := call("event.respond", map[string]any{"id": inv.ID, "answer": "needsAction"}); code(err) != connectors.CodeInvalid {
		t.Fatalf("an unknown answer: %v", err)
	}
	fb := must[struct{ FreeBusy []calendar.FreeBusy }](t, call, "freeBusy", map[string]any{"calendars": []string{"primary"}, "people": []string{"mia@example.test", "zed@example.test"},
		"window": map[string]string{"from": "2026-12-02T00:00:00Z", "to": "2026-12-03T00:00:00Z"}})
	if len(fb.FreeBusy) != 3 {
		t.Fatalf("free/busy: %+v", fb)
	}
	if b := fb.FreeBusy[0].Busy; len(b) != 2 || b[0].Start != "2026-12-02T14:00:00Z" || b[1].End != "2026-12-02T17:00:00Z" {
		t.Fatalf("own calendar: %+v", fb.FreeBusy[0])
	}
	if b := fb.FreeBusy[1].Busy; len(b) != 1 || b[0].Start != "2026-12-02T09:00:00Z" || fb.FreeBusy[1].Error != "" {
		t.Fatalf("mia: %+v", fb.FreeBusy[1])
	}
	if fb.FreeBusy[2].Error == "" {
		t.Fatalf("an unknown person: %+v", fb.FreeBusy[2])
	}
}

// Calendars map Graph's default calendar to primary and edit rights to
// access.
func TestCalendars(t *testing.T) {
	_, srv := server(graphtest.Options{})
	defer srv.Close()
	cals := must[struct{ Calendars []calendar.Calendar }](t, open(t, microsoft.Options{Base: srv.URL}, "token-1"), "calendar.list", map[string]any{})
	want := map[string]string{"AAMkCal-ana": "owner", "AAMkCal-birthdays": "reader", "AAMkCal-team": "writer", "AAMkCal-mia": "reader"}
	if len(cals.Calendars) != 4 {
		t.Fatalf("calendars: %+v", cals)
	}
	for _, c := range cals.Calendars {
		if want[c.ID] != c.Access || c.Primary != (c.ID == "AAMkCal-ana") {
			t.Fatalf("calendar %+v", c)
		}
	}
}

// Graph's refusals reach the caller as the contract's codes (recorded
// responses written from Graph's reference, until real ones on Dec 15).
func TestCassette(t *testing.T) {
	p := cassette.Replay(t, "testdata/errors.json")
	call := open(t, microsoft.Options{Base: "https://graph.microsoft.test/v1.0", HTTP: p.Client()}, "token-1")
	if _, err := call("event.update", map[string]any{"calendar": "primary", "id": "AAMkEv1", "etag": `W/"old"`, "set": map[string]any{"title": "x"}}); code(err) != connectors.CodeConflict {
		t.Fatalf("a stale etag: %v", err)
	}
	if _, err := call("event.update", map[string]any{"calendar": "primary", "id": "AAMkEv1", "set": map[string]any{"title": "x"}}); code(err) != connectors.CodeConflict {
		t.Fatalf("Graph's 412: %v", err)
	}
	stale := "ms1." + b64(`{"d":"https://graph.microsoft.test/v1.0/me/calendars/AAMkCal-ana/calendarView/delta?$deltatoken=old"}`)
	if _, err := call("event.list", map[string]any{"calendar": "primary", "cursor": stale}); code(err) != connectors.CodeInvalid || !strings.Contains(err.Error(), calendar.CodeCursorExpired) {
		t.Fatalf("an old delta link: %v", err)
	}
	_, err := call("event.get", map[string]any{"calendar": "primary", "id": "AAMkEv1"})
	if code(err) != connectors.CodeRateLimited || !strings.Contains(err.Error(), "retry after 7s") {
		t.Fatalf("throttled: %v", err)
	}
	if _, err := call("event.get", map[string]any{"calendar": "primary", "id": "AAMkEv1"}); code(err) != connectors.CodeUnavailable {
		t.Fatalf("Graph unavailable: %v", err)
	}
	if _, err := call("event.get", map[string]any{"calendar": "primary", "id": "AAMkEv1"}); code(err) != connectors.CodeAuth {
		t.Fatalf("an expired token: %v", err)
	}
}

// A cursor is only one this type gave, and a link in it only Graph's.
func TestCursorChecks(t *testing.T) {
	_, srv := server(graphtest.Options{})
	defer srv.Close()
	call := open(t, microsoft.Options{Base: srv.URL}, "token-1")
	for _, cur := range []string{"opaque", "ms1." + b64(`{"d":"https://evil.example/steal"}`), "ms1.!!"} {
		if _, err := call("event.list", map[string]any{"cursor": cur}); code(err) != connectors.CodeInvalid {
			t.Fatalf("cursor %q: %v", cur, err)
		}
	}
	if _, err := call("event.list", map[string]any{}); code(err) != connectors.CodeInvalid {
		t.Fatalf("no window: %v", err)
	}
	if _, err := call("event.create", map[string]any{"key": "x", "event": map[string]any{"title": "Extra dates",
		"start": map[string]string{"local": "2026-12-01T10:00:00", "zone": "UTC"}, "end": map[string]string{"local": "2026-12-01T11:00:00", "zone": "UTC"},
		"recurrence": map[string]any{"rrule": "FREQ=WEEKLY", "rdate": []string{"2026-12-03T10:00:00Z"}}}}); code(err) != connectors.CodeInvalid {
		t.Fatalf("an RDATE: %v", err)
	}
}

// The Registrar makes a subscription per calendar once Graph's check of
// the URL is answered, renews them in place (once, though asked twice),
// makes one Graph dropped again and removes them; the Receiver checks
// clientState and names the calendar.
func TestPush(t *testing.T) {
	impl := microsoft.Impl(microsoft.Options{})
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	validated := 0
	s, srv := server(graphtest.Options{Now: func() time.Time { return now }, Validate: func(u string) (int, string, string) {
		validated++
		parsed, _ := url.Parse(u)
		a, ok := impl.Challenge.Challenge(adapter.Callback{Method: http.MethodPost, Path: parsed.Path, Query: parsed.RawQuery})
		if !ok {
			return 400, "text/plain", "refused"
		}
		return 200, a.ContentType, a.Body
	}})
	defer srv.Close()
	o := microsoft.Options{Base: srv.URL, Now: func() time.Time { return now }}
	r := microsoft.Impl(o).Register
	hook := "https://axiom.example/hooks/cx/h1"
	// No calendarsChanged subscription exists in Graph: nothing is made.
	if reg, _, err := r.Register(ctxFor(""), conn("token-1", ""), hook, []string{"calendarsChanged"}); err != nil || len(s.Subscriptions()) != 0 || !reg.ExpiresAt.IsZero() {
		t.Fatalf("calendars only: %+v %v", reg, err)
	}
	reg, secret, err := r.Register(ctxFor(""), conn("token-1", ""), hook, []string{"eventChanged"})
	if err != nil || secret == "" {
		t.Fatalf("register: %v", err)
	}
	subs := s.Subscriptions()
	if len(subs) != 4 || validated != 4 {
		t.Fatalf("subscriptions %d, validated %d", len(subs), validated)
	}
	for _, x := range subs {
		if x.ClientState != secret || !strings.HasPrefix(x.URL, hook+"?calendar=") {
			t.Fatalf("subscription %+v", x)
		}
	}
	if reg.ExpiresAt.IsZero() || reg.ExpiresAt.After(now.Add(graphtest.MaxSubscription)) {
		t.Fatalf("expires %v", reg.ExpiresAt)
	}
	// A notification from the team calendar's subscription.
	var team graphtest.Subscription
	for _, x := range subs {
		if strings.HasSuffix(x.Resource, "AAMkCal-team/events") {
			team = x
		}
	}
	u, body := s.Notify(team.ID, "updated", "AAMkEv42")
	parsed, _ := url.Parse(u)
	cb := adapter.Callback{Method: http.MethodPost, Path: parsed.Path, Query: parsed.RawQuery, Body: body, ReceivedAt: now}
	evs, err := impl.Receive.Receive(ctxFor(""), conn("token-1", secret), cb)
	if err != nil || len(evs) != 1 || evs[0].Name != "eventChanged" {
		t.Fatalf("receive: %+v %v", evs, err)
	}
	var p map[string]string
	_ = json.Unmarshal(evs[0].Payload, &p)
	if p["calendar"] != "AAMkCal-team" || p["event"] != "AAMkEv42" || p["id"] != evs[0].ID {
		t.Fatalf("payload %v", p)
	}
	again, _ := impl.Receive.Receive(ctxFor(""), conn("token-1", secret), cb)
	if again[0].ID != evs[0].ID {
		t.Fatal("the same notification is another event")
	}
	_, del := s.Notify(team.ID, "deleted", "AAMkEv42")
	cb.Body = del
	if evs, _ := impl.Receive.Receive(ctxFor(""), conn("token-1", secret), cb); len(evs) != 2 || evs[1].Name != "eventRemoved" {
		t.Fatalf("a delete: %+v", evs)
	}
	if _, err := impl.Receive.Receive(ctxFor(""), conn("token-1", "other"), cb); code(err) != connectors.CodeAuth {
		t.Fatalf("a wrong clientState: %v", err)
	}
	cb.Query = ""
	if _, err := impl.Receive.Receive(ctxFor(""), conn("token-1", secret), cb); code(err) != connectors.CodeInvalid {
		t.Fatalf("no calendar: %v", err)
	}
	// Renewal a day later, asked twice: the same subscriptions, renewed.
	now = now.Add(48 * time.Hour)
	before := len(s.Requests())
	reg2, changed, err := r.Update(ctxFor(""), conn("token-1", secret), reg, hook, []string{"eventChanged"})
	if err != nil || changed != "" {
		t.Fatalf("update: %q %v", changed, err)
	}
	reg3, _, err := r.Update(ctxFor(""), conn("token-1", secret), reg2, hook, []string{"eventChanged"})
	if err != nil {
		t.Fatal(err)
	}
	after := s.Subscriptions()
	if len(after) != 4 || validated != 4 {
		t.Fatalf("renewal made subscriptions: %d, validated %d", len(after), validated)
	}
	for i := range after {
		if after[i].ID != subs[i].ID || !after[i].Expires.After(subs[i].Expires) {
			t.Fatalf("not renewed in place: %+v then %+v", subs[i], after[i])
		}
	}
	for _, req := range s.Requests()[before:] {
		if strings.HasPrefix(req, "POST /subscriptions") {
			t.Fatalf("renewal posted a subscription: %v", s.Requests()[before:])
		}
	}
	if !reg3.ExpiresAt.After(reg.ExpiresAt) {
		t.Fatalf("expiry %v then %v", reg.ExpiresAt, reg3.ExpiresAt)
	}
	// One Graph dropped is made again; the rest are kept.
	s.Drop(team.ID)
	reg4, _, err := r.Update(ctxFor(""), conn("token-1", secret), reg3, hook, []string{"eventChanged"})
	if err != nil || len(s.Subscriptions()) != 4 || validated != 5 {
		t.Fatalf("after a drop: %d subscriptions, %d validated, %v", len(s.Subscriptions()), validated, err)
	}
	// Removing them all.
	if err := r.Unregister(ctxFor(""), conn("token-1", secret), reg4); err != nil || len(s.Subscriptions()) != 0 {
		t.Fatalf("unregister: %d left, %v", len(s.Subscriptions()), err)
	}
}

// A refused validation makes no subscription, and those made are removed.
func TestPushValidationRefused(t *testing.T) {
	n := 0
	s, srv := server(graphtest.Options{Validate: func(u string) (int, string, string) {
		n++
		if n == 2 {
			return 200, "text/plain", "wrong"
		}
		parsed, _ := url.Parse(u)
		return 200, "text/plain", parsed.Query().Get("validationToken")
	}})
	defer srv.Close()
	_, _, err := microsoft.Impl(microsoft.Options{Base: srv.URL}).Register.Register(ctxFor(""), conn("token-1", ""), "https://axiom.example/hooks/cx/h1", []string{"eventChanged"})
	if err == nil || len(s.Subscriptions()) != 0 {
		t.Fatalf("a failed validation: %v, %d left", err, len(s.Subscriptions()))
	}
}
