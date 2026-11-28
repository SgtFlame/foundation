// Package graphtest is an in-memory Microsoft Graph (v1.0 calendar) for
// the calendar.microsoft type's tests (forge 28k), written from Graph's
// reference as caldavtest was from the RFCs and googletest from Google's:
// /me/calendar and /me/calendars, events created with transactionId (a
// second create with it returns the first), read, patched and deleted
// with If-Match (412), series kept as a patternedRecurrence and expanded
// into occurrences whose ids are the master's and the day's, an
// occurrence written in place becoming an exception and one deleted
// becoming a cancelled occurrence, /instances, /calendarView and its
// delta (pages, skip and delta tokens, @removed), accept,
// tentativelyAccept and decline, getSchedule, and change notification
// subscriptions whose URL is validated with ?validationToken= before
// they are made. Bearer tokens are checked; Fail scripts refusals and
// Expire makes every delta link too old. Times are always answered in
// UTC, as the type always asks (Prefer: outlook.timezone="UTC").
package graphtest

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SgtFlame/foundation/backend/features/calendar/when"
)

// Calendar is a calendar resource.
type Calendar struct {
	ID                string `json:"id"`
	Name              string `json:"name"`
	HexColor          string `json:"hexColor,omitempty"`
	IsDefaultCalendar bool   `json:"isDefaultCalendar"`
	CanEdit           bool   `json:"canEdit"`
	Owner             *Email `json:"owner,omitempty"`
}

// Email is an emailAddress.
type Email struct {
	Name    string `json:"name,omitempty"`
	Address string `json:"address"`
}

// Time is a dateTimeTimeZone.
type Time struct {
	DateTime string `json:"dateTime"`
	TimeZone string `json:"timeZone"`
}

// Status is a responseStatus.
type Status struct {
	Response string `json:"response"`
	Time     string `json:"time,omitempty"`
}

// Attendee is an attendee.
type Attendee struct {
	Type         string  `json:"type,omitempty"`
	Status       *Status `json:"status,omitempty"`
	EmailAddress Email   `json:"emailAddress"`
}

// Pattern is a recurrencePattern.
type Pattern struct {
	Type           string   `json:"type"`
	Interval       int      `json:"interval"`
	Month          int      `json:"month,omitempty"`
	DayOfMonth     int      `json:"dayOfMonth,omitempty"`
	DaysOfWeek     []string `json:"daysOfWeek,omitempty"`
	FirstDayOfWeek string   `json:"firstDayOfWeek,omitempty"`
	Index          string   `json:"index,omitempty"`
}

// Range is a recurrenceRange.
type Range struct {
	Type                string `json:"type"`
	StartDate           string `json:"startDate"`
	EndDate             string `json:"endDate,omitempty"`
	RecurrenceTimeZone  string `json:"recurrenceTimeZone,omitempty"`
	NumberOfOccurrences int    `json:"numberOfOccurrences,omitempty"`
}

// Recurrence is a patternedRecurrence.
type Recurrence struct {
	Pattern Pattern `json:"pattern"`
	Range   Range   `json:"range"`
}

// Event is an event as kept: its start and end in their own zone.
type Event struct {
	ID             string      `json:"id"`
	Subject        string      `json:"subject,omitempty"`
	BodyType       string      `json:"-"`
	BodyText       string      `json:"-"`
	Start          Time        `json:"-"`
	End            Time        `json:"-"`
	IsAllDay       bool        `json:"-"`
	IsCancelled    bool        `json:"-"`
	IsOrganizer    bool        `json:"-"`
	ShowAs         string      `json:"-"`
	Location       string      `json:"-"`
	Organizer      Email       `json:"-"`
	Attendees      []Attendee  `json:"-"`
	Response       string      `json:"-"` // the account's own answer
	Recurrence     *Recurrence `json:"-"`
	SeriesMasterID string      `json:"-"`
	OriginalStart  time.Time   `json:"-"`
	TransactionID  string      `json:"-"`
	JoinURL        string      `json:"-"`

	calendar  string
	etag      int
	seq       int // the change sequence a delta reads
	modified  time.Time
	deleted   bool
	cancelled map[string]int // a master's cancelled occurrences: day → seq
}

// Subscription is a change notification subscription.
type Subscription struct {
	ID          string    `json:"id"`
	Resource    string    `json:"resource"`
	ChangeType  string    `json:"changeType"`
	URL         string    `json:"notificationUrl"`
	ClientState string    `json:"clientState,omitempty"`
	Expires     time.Time `json:"expirationDateTime"`
}

// Options configure the server.
type Options struct {
	// Token is the access token it takes (token-1 when empty).
	Token string
	// Address is the account's (ana@example.test when empty).
	Address string
	// Calendars replace the default ones: the account's own Calendar (the
	// default), its Birthdays, a shared Team calendar it edits and a
	// colleague's it may only read.
	Calendars []Calendar
	// Now is the clock.
	Now func() time.Time
	// PageSize caps a page when the request asks for none (100 when
	// zero).
	PageSize int
	// Validate makes Graph's check of a new subscription's URL: a POST to
	// it with ?validationToken=, whose answer must be the token. When nil,
	// it is posted over HTTP.
	Validate func(url string) (status int, contentType, body string)
	// Schedules are other people's busy items for getSchedule, by address.
	Schedules map[string][]ScheduleItem
}

// ScheduleItem is a getSchedule item.
type ScheduleItem struct {
	Status string `json:"status"`
	Start  Time   `json:"start"`
	End    Time   `json:"end"`
}

type failure struct {
	status     int
	code       string
	retryAfter string
}

// Server is the fake Graph.
type Server struct {
	o Options

	mu       sync.Mutex
	cals     []Calendar
	events   map[string]*Event // by id, every calendar's
	removed  []tomb            // deleted items, for deltas
	seq      int
	minSeq   int
	fail     []failure
	subs     map[string]*Subscription
	requests []string
}

// tomb is a deleted item a delta reports @removed.
type tomb struct {
	id       string
	calendar string
	seq      int
	master   *Event // a deleted series: each occurrence in the window is removed
}

// New makes a server.
func New(o Options) *Server {
	if o.Token == "" {
		o.Token = "token-1"
	}
	if o.Address == "" {
		o.Address = "ana@example.test"
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.PageSize <= 0 {
		o.PageSize = 100
	}
	cals := o.Calendars
	if cals == nil {
		me := &Email{Name: "Ana", Address: o.Address}
		cals = []Calendar{
			{ID: "AAMkCal-ana", Name: "Calendar", HexColor: "#a8d695", IsDefaultCalendar: true, CanEdit: true, Owner: me},
			{ID: "AAMkCal-birthdays", Name: "Birthdays", CanEdit: false, Owner: me},
			{ID: "AAMkCal-team", Name: "Team", HexColor: "#f4a4a4", CanEdit: true, Owner: &Email{Name: "Dana", Address: "dana@example.test"}},
			{ID: "AAMkCal-mia", Name: "Mia", CanEdit: false, Owner: &Email{Name: "Mia", Address: "mia@example.test"}},
		}
	}
	return &Server{o: o, cals: cals, events: map[string]*Event{}, subs: map[string]*Subscription{}}
}

// Fail makes the next request refused with status and Graph's error code
// (TooManyRequests, ErrorItemNotFound, …) and, given, a Retry-After.
func (s *Server) Fail(status int, code, retryAfter string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fail = append(s.fail, failure{status, code, retryAfter})
}

// Expire makes every delta link given so far too old (410
// SyncStateNotFound).
func (s *Server) Expire() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.minSeq = s.seq + 1
}

// SetToken changes the access token it takes.
func (s *Server) SetToken(t string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.o.Token = t
}

// Requests are the requests so far, "METHOD path".
func (s *Server) Requests() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.requests...)
}

// Subscriptions are the subscriptions, by resource.
func (s *Server) Subscriptions() []Subscription {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Subscription
	for _, x := range s.subs {
		out = append(out, *x)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Resource < out[j].Resource })
	return out
}

// Drop removes a subscription as Graph does when it lapses.
func (s *Server) Drop(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.subs, id)
}

// Notify is the request Graph would send a subscription for a change to
// an event: its URL and body.
func (s *Server) Notify(subID, changeType, eventID string) (string, []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	x := s.subs[subID]
	if x == nil {
		return "", nil
	}
	data := map[string]any{"@odata.type": "#Microsoft.Graph.Event", "@odata.id": "Users/ana/Events/" + eventID, "id": eventID}
	if e := s.events[eventID]; e != nil && changeType != "deleted" {
		data["@odata.etag"] = etag(e)
	}
	n := map[string]any{"subscriptionId": x.ID, "subscriptionExpirationDateTime": x.Expires.Format(time.RFC3339), "changeType": changeType,
		"resource": "Users/ana/Events/" + eventID, "resourceData": data, "clientState": x.ClientState, "tenantId": "tenant-1"}
	raw, _ := json.Marshal(map[string]any{"value": []any{n}})
	return x.URL, raw
}

// Put stores an event as if made at the service by its organizer (an
// invitation the account received when the organizer is someone else).
func (s *Server) Put(cal string, e Event) Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e.ID == "" {
		e.ID = newID()
	}
	e.calendar = cal
	if e.Organizer.Address == "" {
		e.Organizer = Email{Address: s.o.Address}
	}
	e.IsOrganizer = strings.EqualFold(e.Organizer.Address, s.o.Address)
	if e.Response == "" {
		e.Response = "none"
		if e.IsOrganizer {
			e.Response = "organizer"
		}
	}
	if e.ShowAs == "" {
		e.ShowAs = "busy"
	}
	s.stamp(&e)
	s.events[e.ID] = &e
	return e
}

func newID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return "AAMkEv" + hex.EncodeToString(b)
}

func (s *Server) stamp(e *Event) {
	s.seq++
	e.seq, e.etag, e.modified = s.seq, s.seq, s.o.Now().UTC()
}

func etag(e *Event) string { return fmt.Sprintf(`W/"DwAAABYAAA%06d"`, e.etag) }

func writeErr(w http.ResponseWriter, status int, code, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"code": code, "message": msg}})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// ServeHTTP answers Graph under its root (the type's Base is the
// server's URL).
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requests = append(s.requests, r.Method+" "+r.URL.Path)
	if r.Header.Get("Authorization") != "Bearer "+s.o.Token {
		writeErr(w, http.StatusUnauthorized, "InvalidAuthenticationToken", "Access token is empty or invalid.")
		return
	}
	if len(s.fail) > 0 {
		f := s.fail[0]
		s.fail = s.fail[1:]
		if f.retryAfter != "" {
			w.Header().Set("Retry-After", f.retryAfter)
		}
		writeErr(w, f.status, f.code, "Scripted refusal.")
		return
	}
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	for i := range parts {
		parts[i], _ = url.PathUnescape(parts[i])
	}
	q := r.URL.Query()
	switch {
	case len(parts) == 2 && parts[0] == "me" && parts[1] == "calendar" && r.Method == http.MethodGet:
		writeJSON(w, 200, s.cals[0])
	case len(parts) == 3 && parts[0] == "me" && parts[1] == "calendar" && parts[2] == "getSchedule" && r.Method == http.MethodPost:
		s.schedule(w, body)
	case len(parts) == 2 && parts[0] == "me" && parts[1] == "calendars" && r.Method == http.MethodGet:
		writeJSON(w, 200, map[string]any{"value": s.cals})
	case len(parts) >= 3 && parts[0] == "me" && parts[1] == "calendars":
		cal := parts[2]
		if s.cal(cal) == nil {
			writeErr(w, 404, "ErrorItemNotFound", "The specified object was not found in the store.")
			return
		}
		rest := parts[3:]
		switch {
		case len(rest) == 1 && rest[0] == "events" && r.Method == http.MethodPost:
			s.create(w, cal, body)
		case len(rest) == 2 && rest[0] == "calendarView" && rest[1] == "delta" && r.Method == http.MethodGet:
			s.delta(w, r, cal)
		case len(rest) == 1 && rest[0] == "calendarView" && r.Method == http.MethodGet:
			s.view(w, cal, q)
		case len(rest) == 2 && rest[0] == "events":
			s.event(w, r, cal, rest[1], body)
		case len(rest) == 3 && rest[0] == "events" && rest[2] == "instances" && r.Method == http.MethodGet:
			s.instances(w, cal, rest[1], q)
		case len(rest) == 3 && rest[0] == "events" && r.Method == http.MethodPost:
			s.respond(w, cal, rest[1], rest[2], body)
		default:
			writeErr(w, 400, "BadRequest", "Unsupported request.")
		}
	case len(parts) >= 1 && parts[0] == "subscriptions":
		s.subscription(w, r, parts[1:], body)
	default:
		writeErr(w, 400, "BadRequest", "Unsupported request: "+r.URL.Path)
	}
}

func (s *Server) cal(id string) *Calendar {
	for i := range s.cals {
		if s.cals[i].ID == id {
			return &s.cals[i]
		}
	}
	return nil
}

// --- times -------------------------------------------------------------

const graphLayout = "2006-01-02T15:04:05.0000000"

func location(zone string) (*time.Location, bool) {
	iana, ok := when.IANA(zone)
	if !ok {
		return nil, false
	}
	loc, err := when.Location(iana)
	return loc, err == nil
}

func parseTime(t Time) (time.Time, bool) {
	loc, ok := location(t.TimeZone)
	if !ok {
		return time.Time{}, false
	}
	for _, l := range []string{"2006-01-02T15:04:05.9999999", "2006-01-02T15:04"} {
		if v, err := time.ParseInLocation(l, t.DateTime, loc); err == nil {
			return v, true
		}
	}
	return time.Time{}, false
}

func utcTime(t time.Time) map[string]string {
	return map[string]string{"dateTime": t.UTC().Format(graphLayout), "timeZone": "UTC"}
}

// span is an event's (or occurrence's) start and end.
func (e *Event) span() (time.Time, time.Time) {
	st, _ := parseTime(e.Start)
	en, _ := parseTime(e.End)
	if e.IsAllDay {
		st, _ = time.Parse("2006-01-02", e.Start.DateTime[:10])
		en, _ = time.Parse("2006-01-02", e.End.DateTime[:10])
	}
	return st, en
}

// --- recurrence --------------------------------------------------------

var weekdays = []string{"sunday", "monday", "tuesday", "wednesday", "thursday", "friday", "saturday"}

func weekdayOf(name string) time.Weekday {
	for i, d := range weekdays {
		if strings.EqualFold(d, name) {
			return time.Weekday(i)
		}
	}
	return -1
}

var indexOf = map[string]int{"first": 1, "second": 2, "third": 3, "fourth": 4, "last": -1}

func validPattern(r *Recurrence) string {
	switch r.Pattern.Type {
	case "daily", "weekly", "absoluteMonthly", "relativeMonthly", "absoluteYearly", "relativeYearly":
	default:
		return "Invalid recurrence pattern type."
	}
	if r.Pattern.Interval < 1 {
		return "The recurrence interval must be at least 1."
	}
	if _, err := time.Parse("2006-01-02", r.Range.StartDate); err != nil {
		return "The recurrence range has no start date."
	}
	switch r.Range.Type {
	case "noEnd", "numbered", "endDate":
	default:
		return "Invalid recurrence range type."
	}
	return ""
}

// matches tells whether a day is one of the pattern's, counting from the
// range's start date.
func matches(p Pattern, first, d time.Time) bool {
	in := func(wd time.Weekday) bool {
		for _, n := range p.DaysOfWeek {
			if weekdayOf(n) == wd {
				return true
			}
		}
		return false
	}
	months := (d.Year()-first.Year())*12 + int(d.Month()) - int(first.Month())
	nth := func() bool {
		want := indexOf[p.Index]
		if want == 0 {
			want = 1
		}
		if want > 0 {
			return (d.Day()-1)/7+1 == want
		}
		return d.AddDate(0, 0, 7).Month() != d.Month()
	}
	switch p.Type {
	case "daily":
		return int(d.Sub(first).Hours()/24)%p.Interval == 0
	case "weekly":
		fdw := weekdayOf(p.FirstDayOfWeek)
		if fdw < 0 {
			fdw = time.Sunday
		}
		weekStart := func(t time.Time) time.Time { return t.AddDate(0, 0, -((int(t.Weekday()) - int(fdw) + 7) % 7)) }
		weeks := int(weekStart(d).Sub(weekStart(first)).Hours() / (24 * 7))
		return in(d.Weekday()) && weeks%p.Interval == 0
	case "absoluteMonthly":
		return d.Day() == p.DayOfMonth && months%p.Interval == 0
	case "relativeMonthly":
		return in(d.Weekday()) && nth() && months%p.Interval == 0
	case "absoluteYearly":
		return int(d.Month()) == p.Month && d.Day() == p.DayOfMonth && (d.Year()-first.Year())%p.Interval == 0
	case "relativeYearly":
		return int(d.Month()) == p.Month && in(d.Weekday()) && nth() && (d.Year()-first.Year())%p.Interval == 0
	}
	return false
}

// occurrence is one occurrence of a series: its id, day and times.
type occurrence struct {
	id         string
	day        string
	start, end time.Time
}

// occurrences gives a master's occurrences overlapping [from, to)
// (cancelled ones too; the caller drops them).
func (s *Server) occurrences(m *Event, from, to time.Time) []occurrence {
	r := m.Recurrence
	first, _ := time.Parse("2006-01-02", r.Range.StartDate)
	loc, ok := location(r.Range.RecurrenceTimeZone)
	if !ok || m.IsAllDay {
		loc = time.UTC
	}
	st, en := m.span()
	dur := en.Sub(st)
	local := st.In(loc)
	if m.IsAllDay {
		local = st
	}
	var out []occurrence
	n := 0
	for d := first; d.Before(to.AddDate(0, 0, 1)) || n == 0; d = d.AddDate(0, 0, 1) {
		if d.Sub(first) > 20*365*24*time.Hour {
			break
		}
		if r.Range.Type == "endDate" && d.Format("2006-01-02") > r.Range.EndDate {
			break
		}
		if r.Range.Type == "numbered" && n >= r.Range.NumberOfOccurrences {
			break
		}
		if !matches(r.Pattern, first, d) {
			if d.After(to) {
				break
			}
			continue
		}
		n++
		at := time.Date(d.Year(), d.Month(), d.Day(), local.Hour(), local.Minute(), local.Second(), 0, loc)
		if at.Before(to) && at.Add(dur).After(from) {
			out = append(out, occurrence{id: m.ID + "_" + d.Format("20060102"), day: d.Format("2006-01-02"), start: at, end: at.Add(dur)})
		}
		if !at.Before(to) {
			break
		}
	}
	return out
}

// instance finds an occurrence by its id: the master and the day.
func (s *Server) instance(id string) (*Event, occurrence, bool) {
	i := strings.LastIndex(id, "_")
	if i < 0 {
		return nil, occurrence{}, false
	}
	m := s.events[id[:i]]
	if m == nil || m.deleted || m.Recurrence == nil {
		return nil, occurrence{}, false
	}
	d, err := time.Parse("20060102", id[i+1:])
	if err != nil {
		return nil, occurrence{}, false
	}
	for _, o := range s.occurrences(m, d.AddDate(0, 0, -1), d.AddDate(0, 0, 2)) {
		if o.id == id {
			return m, o, true
		}
	}
	return nil, occurrence{}, false
}

// virtual is an occurrence never written: its series' fields at its own
// times.
func virtual(m *Event, o occurrence) *Event {
	v := *m
	v.ID, v.SeriesMasterID, v.OriginalStart, v.Recurrence, v.cancelled = o.id, m.ID, o.start, nil, nil
	if m.IsAllDay {
		v.Start = Time{DateTime: o.start.Format("2006-01-02") + "T00:00:00.0000000", TimeZone: "UTC"}
		v.End = Time{DateTime: o.end.Format("2006-01-02") + "T00:00:00.0000000", TimeZone: "UTC"}
	} else {
		v.Start = Time{DateTime: o.start.In(time.UTC).Format(graphLayout), TimeZone: "UTC"}
		v.End = Time{DateTime: o.end.In(time.UTC).Format(graphLayout), TimeZone: "UTC"}
	}
	return &v
}

// --- the resource as Graph writes it -----------------------------------

func (s *Server) render(e *Event, withCancelled bool) map[string]any {
	st, en := e.span()
	out := map[string]any{"@odata.etag": etag(e), "id": e.ID, "subject": e.Subject, "isAllDay": e.IsAllDay, "isCancelled": e.IsCancelled,
		"isOrganizer": e.IsOrganizer, "showAs": e.ShowAs, "iCalUId": "040000008200E" + e.ID, "webLink": "https://outlook.office365.com/owa/?itemid=" + url.QueryEscape(e.ID),
		"lastModifiedDateTime": e.modified.Format(time.RFC3339), "originalStartTimeZone": e.Start.TimeZone, "originalEndTimeZone": e.End.TimeZone,
		"organizer":      map[string]any{"emailAddress": e.Organizer},
		"responseStatus": map[string]any{"response": e.Response, "time": "0001-01-01T00:00:00Z"},
		"location":       map[string]any{"displayName": e.Location},
		"body":           map[string]any{"contentType": "text", "content": e.BodyText},
	}
	if e.IsAllDay {
		out["start"] = map[string]string{"dateTime": st.Format("2006-01-02") + "T00:00:00.0000000", "timeZone": "UTC"}
		out["end"] = map[string]string{"dateTime": en.Format("2006-01-02") + "T00:00:00.0000000", "timeZone": "UTC"}
	} else {
		out["start"], out["end"] = utcTime(st), utcTime(en)
	}
	atts := []any{}
	for _, a := range e.Attendees {
		atts = append(atts, a)
	}
	out["attendees"] = atts
	if e.TransactionID != "" {
		out["transactionId"] = e.TransactionID
	}
	if e.JoinURL != "" {
		out["onlineMeeting"] = map[string]string{"joinUrl": e.JoinURL}
	}
	switch {
	case e.Recurrence != nil:
		out["type"], out["recurrence"] = "seriesMaster", e.Recurrence
		if withCancelled {
			days := []string{}
			for d := range e.cancelled {
				days = append(days, "OID."+e.ID+"."+d)
			}
			sort.Strings(days)
			out["cancelledOccurrences"] = days
		}
	case e.SeriesMasterID != "":
		out["seriesMasterId"] = e.SeriesMasterID
		out["originalStart"] = e.OriginalStart.UTC().Format(time.RFC3339)
		if s.events[e.ID] == e {
			out["type"] = "exception"
		} else {
			out["type"] = "occurrence"
		}
	default:
		out["type"] = "singleInstance"
	}
	return out
}

// --- writes ------------------------------------------------------------

// input is an event as a request writes it.
type input struct {
	Subject *string `json:"subject"`
	Body    *struct {
		ContentType string `json:"contentType"`
		Content     string `json:"content"`
	} `json:"body"`
	Start    *Time   `json:"start"`
	End      *Time   `json:"end"`
	IsAllDay *bool   `json:"isAllDay"`
	ShowAs   *string `json:"showAs"`
	Location *struct {
		DisplayName string `json:"displayName"`
	} `json:"location"`
	Attendees     *[]Attendee `json:"attendees"`
	Recurrence    *Recurrence `json:"recurrence"`
	TransactionID string      `json:"transactionId"`
	IsCancelled   *bool       `json:"isCancelled"`
}

// apply writes a request's fields onto an event, as Graph's PATCH does:
// answers are kept for attendees already there.
func apply(e *Event, in input) string {
	if in.Subject != nil {
		e.Subject = *in.Subject
	}
	if in.Body != nil {
		e.BodyType, e.BodyText = in.Body.ContentType, in.Body.Content
	}
	if in.IsAllDay != nil {
		e.IsAllDay = *in.IsAllDay
	}
	if in.Start != nil {
		e.Start = *in.Start
	}
	if in.End != nil {
		e.End = *in.End
	}
	if in.ShowAs != nil {
		e.ShowAs = *in.ShowAs
	}
	if in.Location != nil {
		e.Location = in.Location.DisplayName
	}
	if in.Attendees != nil {
		var next []Attendee
		for _, a := range *in.Attendees {
			st := &Status{Response: "none"}
			for _, old := range e.Attendees {
				if strings.EqualFold(old.EmailAddress.Address, a.EmailAddress.Address) && old.Status != nil {
					st = old.Status
				}
			}
			a.Status = st
			next = append(next, a)
		}
		e.Attendees = next
	}
	if in.Recurrence != nil {
		e.Recurrence = in.Recurrence
	}
	// Check what was written.
	if _, ok := parseTime(e.Start); !ok {
		return "The start time zone or time is not valid."
	}
	if _, ok := parseTime(e.End); !ok {
		return "The end time zone or time is not valid."
	}
	st, en := e.span()
	if en.Before(st) {
		return "The end of the event is before its start."
	}
	if e.IsAllDay && (!strings.HasSuffix(e.Start.DateTime, "T00:00:00") && !strings.Contains(e.Start.DateTime, "T00:00:00.")) {
		return "An all-day event starts and ends at midnight."
	}
	if e.Recurrence != nil {
		if msg := validPattern(e.Recurrence); msg != "" {
			return msg
		}
	}
	return ""
}

func (s *Server) create(w http.ResponseWriter, cal string, body []byte) {
	c := s.cal(cal)
	if !c.CanEdit {
		writeErr(w, 403, "ErrorAccessDenied", "Access is denied. Check credentials and try again.")
		return
	}
	var in input
	if err := json.Unmarshal(body, &in); err != nil {
		writeErr(w, 400, "BadRequest", "Unable to read JSON request payload.")
		return
	}
	if in.TransactionID != "" {
		for _, e := range s.events {
			if e.TransactionID == in.TransactionID && !e.deleted {
				writeJSON(w, 201, s.render(e, false))
				return
			}
		}
	}
	e := &Event{ID: newID(), calendar: cal, ShowAs: "busy", IsOrganizer: true, Response: "organizer", TransactionID: in.TransactionID,
		Organizer: Email{Name: c.Owner.Name, Address: c.Owner.Address}}
	if msg := apply(e, in); msg != "" {
		writeErr(w, 400, "ErrorInvalidRequest", msg)
		return
	}
	s.stamp(e)
	s.events[e.ID] = e
	writeJSON(w, 201, s.render(e, false))
}

// lookup finds an event or occurrence of a calendar: the kept event (an
// exception is kept under its occurrence's id), else a virtual
// occurrence with its master.
func (s *Server) lookup(cal, id string) (e *Event, master *Event, o occurrence, ok bool) {
	if e := s.events[id]; e != nil && !e.deleted && e.calendar == cal {
		if e.SeriesMasterID != "" {
			m := s.events[e.SeriesMasterID]
			return e, m, occurrence{}, m != nil && !m.deleted
		}
		return e, nil, occurrence{}, true
	}
	m, o, found := s.instance(id)
	if !found || m.calendar != cal {
		return nil, nil, occurrence{}, false
	}
	if _, gone := m.cancelled[o.day]; gone {
		return nil, nil, occurrence{}, false
	}
	return virtual(m, o), m, o, true
}

func (s *Server) event(w http.ResponseWriter, r *http.Request, cal, id string, body []byte) {
	e, master, o, ok := s.lookup(cal, id)
	if !ok {
		writeErr(w, 404, "ErrorItemNotFound", "The specified object was not found in the store.")
		return
	}
	kept := s.events[e.ID] == e
	if m := r.Header.Get("If-Match"); m != "" && r.Method != http.MethodGet && m != etag(e) {
		writeErr(w, 412, "ErrorIrresolvableConflict", "The send or update operation could not be performed because the change key passed in the request does not match the current change key for the item.")
		return
	}
	withCancelled := strings.Contains(r.URL.Query().Get("$select"), "cancelledOccurrences")
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, 200, s.render(e, withCancelled))
	case http.MethodPatch:
		if !s.cal(cal).CanEdit {
			writeErr(w, 403, "ErrorAccessDenied", "Access is denied. Check credentials and try again.")
			return
		}
		var in input
		if err := json.Unmarshal(body, &in); err != nil {
			writeErr(w, 400, "BadRequest", "Unable to read JSON request payload.")
			return
		}
		next := *e
		if master != nil {
			in.Recurrence = nil // an occurrence keeps no rule
		}
		if msg := apply(&next, in); msg != "" {
			writeErr(w, 400, "ErrorInvalidRequest", msg)
			return
		}
		if !kept { // an occurrence written becomes an exception
			next.OriginalStart = o.start
		}
		s.stamp(&next)
		s.events[next.ID] = &next
		writeJSON(w, 200, s.render(&next, false))
	case http.MethodDelete:
		if !s.cal(cal).CanEdit {
			writeErr(w, 403, "ErrorAccessDenied", "Access is denied. Check credentials and try again.")
			return
		}
		s.seq++
		switch {
		case master != nil: // an occurrence or exception: cancelled in its series
			day := e.OriginalStart.In(s.zoneOf(master)).Format("2006-01-02")
			if master.IsAllDay {
				day = e.OriginalStart.Format("2006-01-02")
			}
			if master.cancelled == nil {
				master.cancelled = map[string]int{}
			}
			master.cancelled[day] = s.seq
			master.etag = s.seq // the master's change key moves, not its place in deltas
			delete(s.events, e.ID)
			s.removed = append(s.removed, tomb{id: e.ID, calendar: cal, seq: s.seq})
		default:
			e.deleted, e.seq = true, s.seq
			t := tomb{id: e.ID, calendar: cal, seq: s.seq}
			if e.Recurrence != nil {
				t.master = e
				for id, x := range s.events {
					if x.SeriesMasterID == e.ID {
						delete(s.events, id)
					}
				}
			}
			s.removed = append(s.removed, t)
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		writeErr(w, 405, "MethodNotAllowed", "Method not allowed.")
	}
}

func (s *Server) zoneOf(m *Event) *time.Location {
	if loc, ok := location(m.Recurrence.Range.RecurrenceTimeZone); ok {
		return loc
	}
	return time.UTC
}

func (s *Server) respond(w http.ResponseWriter, cal, id, action string, body []byte) {
	resp := map[string]string{"accept": "accepted", "tentativelyAccept": "tentativelyAccepted", "decline": "declined"}[action]
	if resp == "" {
		writeErr(w, 400, "BadRequest", "Unsupported action.")
		return
	}
	e, _, _, ok := s.lookup(cal, id)
	if !ok || s.events[e.ID] != e {
		writeErr(w, 404, "ErrorItemNotFound", "The specified object was not found in the store.")
		return
	}
	if e.IsOrganizer {
		writeErr(w, 400, "ErrorInvalidRequest", "Your request can't be completed. You can't respond to a meeting you organized.")
		return
	}
	e.Response = resp
	for i := range e.Attendees {
		if strings.EqualFold(e.Attendees[i].EmailAddress.Address, s.o.Address) {
			e.Attendees[i].Status = &Status{Response: resp, Time: s.o.Now().UTC().Format(time.RFC3339)}
		}
	}
	s.stamp(e)
	w.WriteHeader(http.StatusAccepted)
}

// --- reads -------------------------------------------------------------

// items are a calendar's events and occurrences overlapping [from, to),
// those changed after since (every one when since is 0), and what was
// removed after since.
func (s *Server) items(cal string, from, to time.Time, since int) []map[string]any {
	var out []map[string]any
	ids := make([]string, 0, len(s.events))
	for id := range s.events {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		e := s.events[id]
		if e.calendar != cal || e.deleted || e.SeriesMasterID != "" {
			continue
		}
		if e.Recurrence == nil {
			st, en := e.span()
			if st.Before(to) && en.After(from) && e.seq > since {
				out = append(out, s.render(e, false))
			}
			continue
		}
		for _, o := range s.occurrences(e, from, to) {
			if _, gone := e.cancelled[o.day]; gone {
				continue
			}
			if x := s.events[o.id]; x != nil {
				if x.seq > since || e.seq > since {
					out = append(out, s.render(x, false))
				}
			} else if e.seq > since {
				out = append(out, s.render(virtual(e, o), false))
			}
		}
	}
	if since > 0 {
		for _, t := range s.removed {
			if t.calendar != cal || t.seq <= since {
				continue
			}
			if t.master != nil {
				for _, o := range s.occurrences(t.master, from, to) {
					out = append(out, map[string]any{"id": o.id, "@removed": map[string]string{"reason": "deleted"}})
				}
				continue
			}
			out = append(out, map[string]any{"id": t.id, "@removed": map[string]string{"reason": "deleted"}})
		}
	}
	return out
}

func pageSize(r *http.Request, def int) int {
	for _, p := range strings.Split(r.Header.Get("Prefer"), ",") {
		k, v, _ := strings.Cut(strings.TrimSpace(p), "=")
		if k == "odata.maxpagesize" {
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				return n
			}
		}
	}
	return def
}

func (s *Server) base(r *http.Request) string { return "http://" + r.Host }

// delta answers a calendar view's delta: a first round from a window, or
// the next page (skiptoken) or round (deltatoken) of one.
func (s *Server) delta(w http.ResponseWriter, r *http.Request, cal string) {
	q := r.URL.Query()
	var since, offset int
	var from, to time.Time
	read := func(tok string, n int) ([]string, bool) {
		f := strings.Split(tok, ".")
		if len(f) != n {
			return nil, false
		}
		return f, true
	}
	switch {
	case q.Get("$skiptoken") != "":
		f, ok := read(q.Get("$skiptoken"), 5)
		if !ok {
			writeErr(w, 400, "BadRequest", "Invalid skip token.")
			return
		}
		since, _ = strconv.Atoi(f[1])
		a, _ := strconv.ParseInt(f[2], 10, 64)
		b, _ := strconv.ParseInt(f[3], 10, 64)
		from, to = time.Unix(a, 0).UTC(), time.Unix(b, 0).UTC()
		offset, _ = strconv.Atoi(f[4])
	case q.Get("$deltatoken") != "":
		f, ok := read(q.Get("$deltatoken"), 4)
		if !ok {
			writeErr(w, 400, "BadRequest", "Invalid delta token.")
			return
		}
		since, _ = strconv.Atoi(f[1])
		a, _ := strconv.ParseInt(f[2], 10, 64)
		b, _ := strconv.ParseInt(f[3], 10, 64)
		from, to = time.Unix(a, 0).UTC(), time.Unix(b, 0).UTC()
	default:
		var err1, err2 error
		from, err1 = time.Parse(time.RFC3339, q.Get("startDateTime"))
		to, err2 = time.Parse(time.RFC3339, q.Get("endDateTime"))
		if err1 != nil || err2 != nil {
			writeErr(w, 400, "ErrorInvalidParameter", "This request requires a time window specified by the query string parameters StartDateTime and EndDateTime.")
			return
		}
	}
	if since > 0 && since < s.minSeq {
		writeErr(w, http.StatusGone, "SyncStateNotFound", "The sync state generation is not found. Please re-synchronize.")
		return
	}
	all := s.items(cal, from, to, since)
	n := pageSize(r, s.o.PageSize)
	path := s.base(r) + "/me/calendars/" + url.PathEscape(cal) + "/calendarView/delta"
	end := min(offset+n, len(all))
	out := map[string]any{"value": all[offset:end]}
	if end < len(all) {
		out["@odata.nextLink"] = path + "?$skiptoken=" + fmt.Sprintf("s.%d.%d.%d.%d", since, from.Unix(), to.Unix(), end)
	} else {
		out["@odata.deltaLink"] = path + "?$deltatoken=" + fmt.Sprintf("d.%d.%d.%d", s.seq, from.Unix(), to.Unix())
	}
	writeJSON(w, 200, out)
}

// view answers /calendarView: every event and occurrence in the window.
func (s *Server) view(w http.ResponseWriter, cal string, q url.Values) {
	from, err1 := time.Parse(time.RFC3339, q.Get("startDateTime"))
	to, err2 := time.Parse(time.RFC3339, q.Get("endDateTime"))
	if err1 != nil || err2 != nil {
		writeErr(w, 400, "ErrorInvalidParameter", "This request requires a time window.")
		return
	}
	writeJSON(w, 200, map[string]any{"value": s.items(cal, from, to, 0)})
}

func (s *Server) instances(w http.ResponseWriter, cal, id string, q url.Values) {
	m := s.events[id]
	if m == nil || m.deleted || m.calendar != cal || m.Recurrence == nil {
		writeErr(w, 404, "ErrorItemNotFound", "The specified object was not found in the store.")
		return
	}
	from, err1 := time.Parse(time.RFC3339, q.Get("startDateTime"))
	to, err2 := time.Parse(time.RFC3339, q.Get("endDateTime"))
	if err1 != nil || err2 != nil {
		writeErr(w, 400, "ErrorInvalidParameter", "This request requires a time window.")
		return
	}
	out := []any{}
	for _, o := range s.occurrences(m, from, to) {
		if _, gone := m.cancelled[o.day]; gone {
			continue
		}
		if x := s.events[o.id]; x != nil {
			out = append(out, s.render(x, false))
		} else {
			out = append(out, s.render(virtual(m, o), false))
		}
	}
	writeJSON(w, 200, map[string]any{"value": out})
}

func (s *Server) schedule(w http.ResponseWriter, body []byte) {
	var in struct {
		Schedules []string `json:"schedules"`
		StartTime Time     `json:"startTime"`
		EndTime   Time     `json:"endTime"`
	}
	if err := json.Unmarshal(body, &in); err != nil {
		writeErr(w, 400, "BadRequest", "Unable to read JSON request payload.")
		return
	}
	from, ok1 := parseTime(in.StartTime)
	to, ok2 := parseTime(in.EndTime)
	if !ok1 || !ok2 {
		writeErr(w, 400, "ErrorInvalidParameter", "The time window is not valid.")
		return
	}
	out := []any{}
	for _, who := range in.Schedules {
		items := []ScheduleItem{}
		known := false
		if strings.EqualFold(who, s.o.Address) {
			known = true
			for _, it := range s.items(s.cals[0].ID, from, to, 0) {
				if it["showAs"] == "free" {
					continue
				}
				items = append(items, ScheduleItem{Status: it["showAs"].(string), Start: toTime(it["start"]), End: toTime(it["end"])})
			}
		} else if its, ok := s.o.Schedules[strings.ToLower(who)]; ok {
			known, items = true, its
		}
		if !known {
			out = append(out, map[string]any{"scheduleId": who, "error": map[string]string{"message": "The recipient was not found.", "responseCode": "ErrorMailRecipientNotFound"}})
			continue
		}
		out = append(out, map[string]any{"scheduleId": who, "availabilityView": "", "scheduleItems": items})
	}
	writeJSON(w, 200, map[string]any{"value": out})
}

func toTime(v any) Time {
	m, _ := v.(map[string]string)
	return Time{DateTime: m["dateTime"], TimeZone: m["timeZone"]}
}

// --- subscriptions -----------------------------------------------------

// MaxSubscription is Graph's longest subscription to Outlook events.
const MaxSubscription = 4230 * time.Minute

func (s *Server) subscription(w http.ResponseWriter, r *http.Request, rest []string, body []byte) {
	switch {
	case len(rest) == 0 && r.Method == http.MethodPost:
		var in struct {
			ChangeType  string `json:"changeType"`
			URL         string `json:"notificationUrl"`
			Resource    string `json:"resource"`
			Expiration  string `json:"expirationDateTime"`
			ClientState string `json:"clientState"`
		}
		if err := json.Unmarshal(body, &in); err != nil || in.URL == "" || in.Resource == "" || in.ChangeType == "" {
			writeErr(w, 400, "InvalidRequest", "The subscription is missing a field.")
			return
		}
		exp, err := time.Parse(time.RFC3339, in.Expiration)
		if err != nil || exp.Sub(s.o.Now()) > MaxSubscription || !exp.After(s.o.Now()) {
			writeErr(w, 400, "InvalidRequest", "Subscription expiration can only be 4230 minutes in the future.")
			return
		}
		if len(in.ClientState) > 128 {
			writeErr(w, 400, "InvalidRequest", "clientState is longer than 128 characters.")
			return
		}
		parts := strings.Split(strings.Trim(in.Resource, "/"), "/")
		if !(len(parts) == 2 && parts[0] == "me" && parts[1] == "events") && !(len(parts) == 4 && parts[1] == "calendars" && parts[3] == "events" && s.cal(parts[2]) != nil) {
			writeErr(w, 400, "ExtensionError", "Operation: Create; Exception: [Status Code: BadRequest; Reason: The resource is not supported]")
			return
		}
		// Graph checks the URL before it makes the subscription.
		tok := "Validation: Testing client application reachability for subscription Request-Id: " + newID()
		s.mu.Unlock()
		status, ct, got := s.validate(in.URL + sep(in.URL) + "validationToken=" + url.QueryEscape(tok))
		s.mu.Lock()
		if status != 200 || !strings.HasPrefix(ct, "text/plain") || got != tok {
			writeErr(w, 400, "ValidationError", "Subscription validation request failed. Notification endpoint must respond with 200 OK to validation request.")
			return
		}
		x := &Subscription{ID: newSubID(), Resource: in.Resource, ChangeType: in.ChangeType, URL: in.URL, ClientState: in.ClientState, Expires: exp.UTC()}
		s.subs[x.ID] = x
		writeJSON(w, 201, map[string]any{"id": x.ID, "resource": x.Resource, "changeType": x.ChangeType, "notificationUrl": x.URL,
			"expirationDateTime": x.Expires.Format(time.RFC3339), "clientState": x.ClientState})
	case len(rest) == 1 && r.Method == http.MethodPatch:
		x := s.subs[rest[0]]
		if x == nil {
			writeErr(w, 404, "ResourceNotFound", "The object was not found.")
			return
		}
		var in struct {
			Expiration string `json:"expirationDateTime"`
		}
		_ = json.Unmarshal(body, &in)
		exp, err := time.Parse(time.RFC3339, in.Expiration)
		if err != nil || exp.Sub(s.o.Now()) > MaxSubscription {
			writeErr(w, 400, "InvalidRequest", "Subscription expiration can only be 4230 minutes in the future.")
			return
		}
		x.Expires = exp.UTC()
		writeJSON(w, 200, map[string]any{"id": x.ID, "resource": x.Resource, "expirationDateTime": x.Expires.Format(time.RFC3339)})
	case len(rest) == 1 && r.Method == http.MethodDelete:
		if s.subs[rest[0]] == nil {
			writeErr(w, 404, "ResourceNotFound", "The object was not found.")
			return
		}
		delete(s.subs, rest[0])
		w.WriteHeader(http.StatusNoContent)
	default:
		writeErr(w, 400, "BadRequest", "Unsupported request.")
	}
}

func sep(u string) string {
	if strings.Contains(u, "?") {
		return "&"
	}
	return "?"
}

func newSubID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	h := hex.EncodeToString(b)
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

func (s *Server) validate(u string) (int, string, string) {
	if s.o.Validate != nil {
		return s.o.Validate(u)
	}
	res, err := http.Post(u, "text/plain", bytes.NewReader(nil))
	if err != nil {
		return 0, "", ""
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 8192))
	return res.StatusCode, res.Header.Get("Content-Type"), string(raw)
}
