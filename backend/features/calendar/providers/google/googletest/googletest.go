// Package googletest is an in-memory Google Calendar API (v3) for the
// calendar.google type's tests (forge 28j), written from Google's API
// reference as caldavtest was from the RFCs: calendarList.list,
// events.list (windows with singleEvents=false, sync tokens, pages and
// the fields parameter), insert with a client id (409 when it exists),
// get, update and patch with If-Match (412), delete (410 once gone),
// occurrences written or deleted in place by their instance id, watch
// and channels.stop, and freeBusy.query. Bearer tokens are checked;
// Fail scripts refusals and Expire makes every sync token too old.
package googletest

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Calendar is a calendarList entry.
type Calendar struct {
	ID              string `json:"id"`
	Summary         string `json:"summary"`
	BackgroundColor string `json:"backgroundColor,omitempty"`
	TimeZone        string `json:"timeZone,omitempty"`
	AccessRole      string `json:"accessRole"`
	Primary         bool   `json:"primary,omitempty"`
}

// Time is a start, end or originalStartTime.
type Time struct {
	Date     string `json:"date,omitempty"`
	DateTime string `json:"dateTime,omitempty"`
	TimeZone string `json:"timeZone,omitempty"`
}

func (t *Time) instant() time.Time {
	if t == nil {
		return time.Time{}
	}
	if t.Date != "" {
		d, _ := time.Parse("2006-01-02", t.Date)
		return d
	}
	d, _ := time.Parse(time.RFC3339, t.DateTime)
	return d
}

// Person is an organizer.
type Person struct {
	Email       string `json:"email,omitempty"`
	DisplayName string `json:"displayName,omitempty"`
	Self        bool   `json:"self,omitempty"`
}

// Attendee is an attendee.
type Attendee struct {
	Email          string `json:"email,omitempty"`
	DisplayName    string `json:"displayName,omitempty"`
	ResponseStatus string `json:"responseStatus,omitempty"`
	Optional       bool   `json:"optional,omitempty"`
	Organizer      bool   `json:"organizer,omitempty"`
	Self           bool   `json:"self,omitempty"`
	Comment        string `json:"comment,omitempty"`
}

// Event is an event resource as kept.
type Event struct {
	Kind              string     `json:"kind"`
	ID                string     `json:"id"`
	Etag              string     `json:"etag"`
	Status            string     `json:"status"`
	HTMLLink          string     `json:"htmlLink,omitempty"`
	Created           string     `json:"created,omitempty"`
	Updated           string     `json:"updated,omitempty"`
	Summary           string     `json:"summary,omitempty"`
	Description       string     `json:"description,omitempty"`
	Location          string     `json:"location,omitempty"`
	Organizer         *Person    `json:"organizer,omitempty"`
	Start             *Time      `json:"start,omitempty"`
	End               *Time      `json:"end,omitempty"`
	Recurrence        []string   `json:"recurrence,omitempty"`
	RecurringEventID  string     `json:"recurringEventId,omitempty"`
	OriginalStartTime *Time      `json:"originalStartTime,omitempty"`
	Transparency      string     `json:"transparency,omitempty"`
	ICalUID           string     `json:"iCalUID,omitempty"`
	Sequence          int        `json:"sequence"`
	Attendees         []Attendee `json:"attendees,omitempty"`
	HangoutLink       string     `json:"hangoutLink,omitempty"`

	seq int
}

// Channel is an open push channel.
type Channel struct {
	ID         string
	ResourceID string
	Token      string
	Address    string
	Calendar   string // "" for the calendar list
	Expires    time.Time
	messages   int
}

// Options configure the server.
type Options struct {
	// Token is the access token it takes (token-1 when empty).
	Token string
	// Email is the account's, its primary calendar's id
	// (ana@example.test when empty).
	Email string
	// Calendars replace the default ones: the primary calendar, a shared
	// team calendar it writes, a holidays calendar it reads and a
	// colleague's it sees free/busy of.
	Calendars []Calendar
	// Now is the clock.
	Now func() time.Time
	// PageSize caps a page (250 when zero), to test paging.
	PageSize int
}

// Server is the fake API.
type Server struct {
	o Options

	mu       sync.Mutex
	cals     []Calendar
	events   map[string]map[string]*Event // calendar → id → event
	seq      int
	minToken int
	fail     []failure
	channels map[string]*Channel
	requests []string
}

type failure struct {
	status int
	reason string
}

// New makes a server.
func New(o Options) *Server {
	if o.Token == "" {
		o.Token = "token-1"
	}
	if o.Email == "" {
		o.Email = "ana@example.test"
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.PageSize <= 0 {
		o.PageSize = 250
	}
	cals := o.Calendars
	if cals == nil {
		cals = []Calendar{
			{ID: o.Email, Summary: o.Email, BackgroundColor: "#9fe1e7", TimeZone: "Europe/London", AccessRole: "owner", Primary: true},
			{ID: "team@group.calendar.google.com", Summary: "Team", BackgroundColor: "#f83a22", TimeZone: "America/New_York", AccessRole: "writer"},
			{ID: "en.uk#holiday@group.v.calendar.google.com", Summary: "Holidays in the United Kingdom", TimeZone: "Europe/London", AccessRole: "reader"},
			{ID: "mia@example.test", Summary: "mia@example.test", TimeZone: "Europe/London", AccessRole: "freeBusyReader"},
		}
	}
	s := &Server{o: o, cals: cals, events: map[string]map[string]*Event{}, channels: map[string]*Channel{}}
	for _, c := range cals {
		s.events[c.ID] = map[string]*Event{}
	}
	return s
}

// Fail makes the next request refused with status and Google's reason
// (rateLimitExceeded, authError, …).
func (s *Server) Fail(status int, reason string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fail = append(s.fail, failure{status, reason})
}

// Expire makes every sync token given so far too old (410).
func (s *Server) Expire() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.minToken = s.seq + 1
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

// Channels are the open channels, by id.
func (s *Server) Channels() []Channel {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Channel
	for _, c := range s.channels {
		out = append(out, *c)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Calendar < out[j].Calendar || (out[i].Calendar == out[j].Calendar && out[i].ID < out[j].ID)
	})
	return out
}

// Ping is the headers of the ping Google sends a channel after a change
// to what it watches (the next message number), or of its first one when
// sync is set.
func (s *Server) Ping(channelID string, sync bool) http.Header {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.channels[channelID]
	if c == nil {
		return nil
	}
	c.messages++
	state, uri := "exists", "https://www.googleapis.com/calendar/v3/calendars/"+url.PathEscape(c.Calendar)+"/events?alt=json"
	if sync {
		state = "sync"
	}
	if c.Calendar == "" {
		uri = "https://www.googleapis.com/calendar/v3/users/me/calendarList?alt=json"
	}
	h := http.Header{}
	h.Set("X-Goog-Channel-ID", c.ID)
	h.Set("X-Goog-Channel-Token", c.Token)
	h.Set("X-Goog-Channel-Expiration", c.Expires.Format(http.TimeFormat))
	h.Set("X-Goog-Resource-ID", c.ResourceID)
	h.Set("X-Goog-Resource-URI", uri)
	h.Set("X-Goog-Resource-State", state)
	h.Set("X-Goog-Message-Number", strconv.Itoa(c.messages))
	return h
}

// Put stores an event as if made at the service (by another client).
func (s *Server) Put(cal string, e Event) Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e.ID == "" {
		e.ID = randomID()
	}
	s.stamp(cal, &e, true)
	s.events[cal][e.ID] = &e
	return e
}

func randomID() string {
	b := make([]byte, 10)
	_, _ = rand.Read(b)
	return strings.Map(func(r rune) rune {
		if r >= 'w' && r <= 'z' {
			return r - 'w' + 'a'
		}
		return r
	}, hex.EncodeToString(b))
}

// stamp gives an event a new sequence number, etag and update time.
func (s *Server) stamp(cal string, e *Event, created bool) {
	s.seq++
	e.seq = s.seq
	e.Kind = "calendar#event"
	e.Etag = fmt.Sprintf("\"%d\"", 3180000000000000+s.seq)
	now := s.o.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	e.Updated = now
	if created {
		e.Created = now
		if e.ICalUID == "" {
			e.ICalUID = e.ID + "@google.com"
		}
		if e.Organizer == nil {
			e.Organizer = &Person{Email: cal, Self: cal == s.o.Email}
		}
	}
	if e.Status == "" {
		e.Status = "confirmed"
	}
	e.HTMLLink = "https://www.google.com/calendar/event?eid=" + e.ID
	for i := range e.Attendees {
		e.Attendees[i].Self = strings.EqualFold(e.Attendees[i].Email, s.o.Email)
	}
	if e.Organizer != nil {
		e.Organizer.Self = strings.EqualFold(e.Organizer.Email, s.o.Email)
	}
}

type gerr struct {
	Error struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Errors  []struct {
			Domain  string `json:"domain"`
			Reason  string `json:"reason"`
			Message string `json:"message"`
		} `json:"errors"`
	} `json:"error"`
}

func writeErr(w http.ResponseWriter, status int, reason, msg string) {
	var e gerr
	e.Error.Code, e.Error.Message = status, msg
	e.Error.Errors = append(e.Error.Errors, struct {
		Domain  string `json:"domain"`
		Reason  string `json:"reason"`
		Message string `json:"message"`
	}{"global", reason, msg})
	if status == http.StatusTooManyRequests || reason == "rateLimitExceeded" || reason == "userRateLimitExceeded" {
		e.Error.Errors[0].Domain = "usageLimits"
	}
	w.Header().Set("Content-Type", "application/json; charset=UTF-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(e)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=UTF-8")
	_ = json.NewEncoder(w).Encode(v)
}

var idPattern = regexp.MustCompile(`^[a-v0-9]{5,}$`)

// ServeHTTP answers the API under its root (the type's Base is the
// server's URL).
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requests = append(s.requests, r.Method+" "+r.URL.EscapedPath())
	if r.Header.Get("Authorization") != "Bearer "+s.o.Token {
		writeErr(w, http.StatusUnauthorized, "authError", "Request had invalid authentication credentials.")
		return
	}
	if len(s.fail) > 0 {
		f := s.fail[0]
		s.fail = s.fail[1:]
		writeErr(w, f.status, f.reason, "Refused as the test asked.")
		return
	}
	var body []byte
	if r.Body != nil {
		body, _ = io.ReadAll(io.LimitReader(r.Body, 1<<20))
	}
	parts := strings.Split(strings.Trim(r.URL.EscapedPath(), "/"), "/")
	for i, p := range parts {
		if u, err := url.PathUnescape(p); err == nil {
			parts[i] = u
		}
	}
	switch {
	case len(parts) == 3 && parts[0] == "users" && parts[2] == "calendarList" && r.Method == http.MethodGet:
		s.calendarList(w, r)
	case len(parts) == 4 && parts[0] == "users" && parts[2] == "calendarList" && parts[3] == "watch" && r.Method == http.MethodPost:
		s.watch(w, body, "")
	case len(parts) == 2 && parts[0] == "channels" && parts[1] == "stop" && r.Method == http.MethodPost:
		s.stop(w, body)
	case len(parts) == 1 && parts[0] == "freeBusy" && r.Method == http.MethodPost:
		s.freeBusy(w, body)
	case len(parts) >= 3 && parts[0] == "calendars" && parts[2] == "events":
		cal := parts[1]
		if _, ok := s.events[cal]; !ok {
			writeErr(w, http.StatusNotFound, "notFound", "Not Found")
			return
		}
		switch {
		case len(parts) == 3 && r.Method == http.MethodGet:
			s.list(w, r, cal)
		case len(parts) == 3 && r.Method == http.MethodPost:
			s.insert(w, cal, body)
		case len(parts) == 4 && parts[3] == "watch" && r.Method == http.MethodPost:
			s.watch(w, body, cal)
		case len(parts) == 4:
			s.event(w, r, cal, parts[3], body)
		default:
			writeErr(w, http.StatusNotFound, "notFound", "Not Found")
		}
	default:
		writeErr(w, http.StatusNotFound, "notFound", "Not Found")
	}
}

func (s *Server) page(r *http.Request, n int) (int, int, string) {
	from, _ := strconv.Atoi(r.URL.Query().Get("pageToken"))
	size := s.o.PageSize
	if m, err := strconv.Atoi(r.URL.Query().Get("maxResults")); err == nil && m > 0 && m < size {
		size = m
	}
	to := min(from+size, n)
	next := ""
	if to < n {
		next = strconv.Itoa(to)
	}
	return from, to, next
}

func (s *Server) calendarList(w http.ResponseWriter, r *http.Request) {
	from, to, next := s.page(r, len(s.cals))
	items := []map[string]any{}
	for _, c := range s.cals[from:to] {
		items = append(items, map[string]any{"kind": "calendar#calendarListEntry", "id": c.ID, "summary": c.Summary, "backgroundColor": c.BackgroundColor,
			"timeZone": c.TimeZone, "accessRole": c.AccessRole, "primary": c.Primary})
	}
	out := map[string]any{"kind": "calendar#calendarList", "items": items}
	if next != "" {
		out["nextPageToken"] = next
	} else {
		out["nextSyncToken"] = fmt.Sprintf("cl-%d", s.seq)
	}
	writeJSON(w, out)
}

func (s *Server) access(cal string) string {
	for _, c := range s.cals {
		if c.ID == cal {
			return c.AccessRole
		}
	}
	return ""
}

// sorted is a calendar's events by id.
func (s *Server) sorted(cal string) []*Event {
	var out []*Event
	for _, e := range s.events[cal] {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].seq < out[j].seq })
	return out
}

func (s *Server) list(w http.ResponseWriter, r *http.Request, cal string) {
	q := r.URL.Query()
	if s.access(cal) == "freeBusyReader" {
		writeErr(w, http.StatusForbidden, "forbidden", "Not allowed to read this calendar's events.")
		return
	}
	var picked []*Event
	next := 0
	if tok := q.Get("syncToken"); tok != "" {
		if q.Get("timeMin") != "" || q.Get("timeMax") != "" || q.Get("updatedMin") != "" {
			writeErr(w, http.StatusBadRequest, "invalid", "Sync token cannot be used with timeMin, timeMax or updatedMin.")
			return
		}
		var n int
		if _, err := fmt.Sscanf(tok, "st-%d", &n); err != nil || n < s.minToken || n > s.seq {
			writeErr(w, http.StatusGone, "fullSyncRequired", "Sync token is no longer valid, a full sync is required.")
			return
		}
		for _, e := range s.sorted(cal) {
			if e.seq > n {
				picked = append(picked, e)
			}
		}
	} else {
		if q.Get("singleEvents") == "true" {
			writeErr(w, http.StatusBadRequest, "invalid", "This fake lists series as series only.")
			return
		}
		minT, _ := time.Parse(time.RFC3339, q.Get("timeMin"))
		maxT, _ := time.Parse(time.RFC3339, q.Get("timeMax"))
		showDeleted := q.Get("showDeleted") == "true"
		for _, e := range s.sorted(cal) {
			cancelled := e.Status == "cancelled"
			if cancelled && e.RecurringEventID == "" && !showDeleted {
				continue
			}
			if m := s.events[cal][e.RecurringEventID]; e.RecurringEventID != "" && !showDeleted && (m == nil || m.Status == "cancelled") {
				continue // a deleted series' exceptions go with it
			}
			start, end := e.Start.instant(), e.End.instant()
			if e.Start == nil {
				start, end = e.OriginalStartTime.instant(), e.OriginalStartTime.instant()
			}
			if !maxT.IsZero() && !start.Before(maxT) {
				continue
			}
			if !minT.IsZero() && len(e.Recurrence) == 0 && !end.After(minT) {
				continue
			}
			picked = append(picked, e)
		}
	}
	next = s.seq
	from, to, nextPage := s.page(r, len(picked))
	out := map[string]any{"kind": "calendar#events", "summary": cal, "timeZone": s.zone(cal)}
	if q.Get("fields") == "" || strings.Contains(q.Get("fields"), "items") {
		items := []*Event{}
		items = append(items, picked[from:to]...)
		out["items"] = items
	}
	if nextPage != "" {
		out["nextPageToken"] = nextPage
	} else {
		out["nextSyncToken"] = fmt.Sprintf("st-%d", next)
	}
	writeJSON(w, out)
}

func (s *Server) zone(cal string) string {
	for _, c := range s.cals {
		if c.ID == cal {
			return c.TimeZone
		}
	}
	return "UTC"
}

func (s *Server) writable(w http.ResponseWriter, cal string) bool {
	if a := s.access(cal); a != "owner" && a != "writer" {
		writeErr(w, http.StatusForbidden, "requiredAccessLevel", "You need to have writer access to this calendar.")
		return false
	}
	return true
}

func (s *Server) insert(w http.ResponseWriter, cal string, body []byte) {
	if !s.writable(w, cal) {
		return
	}
	var e Event
	if err := json.Unmarshal(body, &e); err != nil {
		writeErr(w, http.StatusBadRequest, "parseError", "Parse Error")
		return
	}
	if e.Start == nil || e.End == nil {
		writeErr(w, http.StatusBadRequest, "required", "Missing time.")
		return
	}
	if len(e.Recurrence) > 0 && e.Start.Date == "" && e.Start.TimeZone == "" {
		writeErr(w, http.StatusBadRequest, "invalid", "Missing time zone definition for start time.")
		return
	}
	if e.ID != "" {
		if !idPattern.MatchString(e.ID) {
			writeErr(w, http.StatusBadRequest, "invalid", "Invalid resource id value.")
			return
		}
		if _, ok := s.events[cal][e.ID]; ok {
			writeErr(w, http.StatusConflict, "duplicate", "The requested identifier already exists.")
			return
		}
	} else {
		e.ID = randomID()
	}
	e.Sequence, e.RecurringEventID, e.OriginalStartTime = 0, "", nil
	s.stamp(cal, &e, true)
	s.events[cal][e.ID] = &e
	writeJSON(w, &e)
}

// instance finds an occurrence's series by its instance id.
func (s *Server) instance(cal, id string) (*Event, *Time) {
	k := strings.LastIndex(id, "_")
	if k <= 0 {
		return nil, nil
	}
	m := s.events[cal][id[:k]]
	if m == nil || len(m.Recurrence) == 0 || m.Status == "cancelled" {
		return nil, nil
	}
	ts := id[k+1:]
	if len(ts) == 8 {
		d, err := time.Parse("20060102", ts)
		if err != nil {
			return nil, nil
		}
		return m, &Time{Date: d.Format("2006-01-02")}
	}
	at, err := time.Parse("20060102T150405Z", ts)
	if err != nil {
		return nil, nil
	}
	zone := m.Start.TimeZone
	loc, err := time.LoadLocation(zone)
	if err != nil {
		loc, zone = time.UTC, "UTC"
	}
	return m, &Time{DateTime: at.In(loc).Format(time.RFC3339), TimeZone: zone}
}

// virtual is an occurrence of a series as Google gives it by its instance
// id before it was written: the series' fields at its original start,
// with the series' etag.
func (s *Server) virtual(cal, id string) *Event {
	m, orig := s.instance(cal, id)
	if m == nil {
		return nil
	}
	e := &Event{Kind: "calendar#event", ID: id, Etag: m.Etag, Status: "confirmed", Summary: m.Summary, Description: m.Description, Location: m.Location, Organizer: m.Organizer,
		Start: orig, Transparency: m.Transparency, ICalUID: m.ICalUID, Attendees: append([]Attendee(nil), m.Attendees...),
		RecurringEventID: m.ID, OriginalStartTime: orig, Sequence: m.Sequence, Updated: m.Updated, HTMLLink: m.HTMLLink}
	d := m.End.instant().Sub(m.Start.instant())
	if orig.Date != "" {
		e.End = &Time{Date: orig.instant().Add(d).Format("2006-01-02")}
	} else {
		loc, _ := time.LoadLocation(orig.TimeZone)
		if loc == nil {
			loc = time.UTC
		}
		e.End = &Time{DateTime: orig.instant().Add(d).In(loc).Format(time.RFC3339), TimeZone: orig.TimeZone}
	}
	return e
}

func (s *Server) event(w http.ResponseWriter, r *http.Request, cal, id string, body []byte) {
	e := s.events[cal][id]
	checked := false
	if e == nil {
		if v := s.virtual(cal, id); v != nil {
			if r.Method != http.MethodGet {
				// Written or deleted in place, it becomes an exception.
				if !s.writable(w, cal) {
					return
				}
				if m := r.Header.Get("If-Match"); m != "" && m != v.Etag {
					writeErr(w, http.StatusPreconditionFailed, "conditionNotMet", "Precondition Failed")
					return
				}
				checked = true
				s.stamp(cal, v, false)
				s.events[cal][id] = v
			}
			e = v
		}
	}
	if e == nil {
		writeErr(w, http.StatusNotFound, "notFound", "Not Found")
		return
	}
	if r.Method == http.MethodGet {
		if s.access(cal) == "freeBusyReader" {
			writeErr(w, http.StatusForbidden, "forbidden", "Not allowed to read this calendar's events.")
			return
		}
		writeJSON(w, e)
		return
	}
	if !s.writable(w, cal) {
		return
	}
	if m := r.Header.Get("If-Match"); !checked && m != "" && m != e.Etag {
		writeErr(w, http.StatusPreconditionFailed, "conditionNotMet", "Precondition Failed")
		return
	}
	switch r.Method {
	case http.MethodDelete:
		if e.Status == "cancelled" {
			writeErr(w, http.StatusGone, "deleted", "Resource has been deleted")
			return
		}
		e.Status = "cancelled"
		s.stamp(cal, e, false)
		if e.RecurringEventID == "" {
			for _, x := range s.events[cal] {
				if x.RecurringEventID == e.ID && x.Status != "cancelled" {
					x.Status = "cancelled"
					s.stamp(cal, x, false)
				}
			}
		}
		w.WriteHeader(http.StatusNoContent)
	case http.MethodPut:
		var n Event
		if err := json.Unmarshal(body, &n); err != nil {
			writeErr(w, http.StatusBadRequest, "parseError", "Parse Error")
			return
		}
		if n.Start == nil || n.End == nil {
			writeErr(w, http.StatusBadRequest, "required", "Missing time.")
			return
		}
		n.ID, n.ICalUID, n.RecurringEventID, n.OriginalStartTime, n.Created = e.ID, e.ICalUID, e.RecurringEventID, e.OriginalStartTime, e.Created
		if n.Organizer == nil {
			n.Organizer = e.Organizer
		}
		n.Sequence = e.Sequence + 1
		n.Status = defaultStatus(n.Status, e.Status)
		s.stamp(cal, &n, false)
		*e = n
		writeJSON(w, e)
	case http.MethodPatch:
		var patch map[string]json.RawMessage
		if err := json.Unmarshal(body, &patch); err != nil {
			writeErr(w, http.StatusBadRequest, "parseError", "Parse Error")
			return
		}
		base, _ := json.Marshal(e)
		var m map[string]json.RawMessage
		_ = json.Unmarshal(base, &m)
		for k, v := range patch {
			switch k {
			case "id", "iCalUID", "recurringEventId", "originalStartTime", "etag", "sequence":
				continue
			}
			m[k] = v
		}
		merged, _ := json.Marshal(m)
		var n Event
		_ = json.Unmarshal(merged, &n)
		n.seq = e.seq
		if _, times := patch["start"]; times {
			n.Sequence = e.Sequence + 1
		}
		if e.Status == "cancelled" && patch["status"] == nil {
			n.Status = "confirmed" // a cancelled occurrence written again
		}
		s.stamp(cal, &n, false)
		*e = n
		writeJSON(w, e)
	default:
		writeErr(w, http.StatusMethodNotAllowed, "methodNotAllowed", "Method Not Allowed")
	}
}

func defaultStatus(s, old string) string {
	if s != "" {
		return s
	}
	if old == "cancelled" {
		return "confirmed"
	}
	return old
}

func (s *Server) watch(w http.ResponseWriter, body []byte, cal string) {
	var req struct {
		ID      string            `json:"id"`
		Type    string            `json:"type"`
		Address string            `json:"address"`
		Token   string            `json:"token"`
		Params  map[string]string `json:"params"`
	}
	if err := json.Unmarshal(body, &req); err != nil || req.ID == "" || req.Type != "web_hook" || !strings.HasPrefix(req.Address, "https://") {
		writeErr(w, http.StatusBadRequest, "invalid", "A channel needs an id, type web_hook and an https address.")
		return
	}
	if cal != "" && s.access(cal) == "freeBusyReader" {
		writeErr(w, http.StatusForbidden, "forbidden", "Not allowed to watch this calendar.")
		return
	}
	if _, dup := s.channels[req.ID]; dup {
		writeErr(w, http.StatusBadRequest, "channelIdNotUnique", "Channel id not unique.")
		return
	}
	ttl := 7 * 24 * time.Hour
	if n, err := strconv.Atoi(req.Params["ttl"]); err == nil && n > 0 && time.Duration(n)*time.Second < ttl {
		ttl = time.Duration(n) * time.Second
	}
	c := &Channel{ID: req.ID, ResourceID: "res-" + randomID(), Token: req.Token, Address: req.Address, Calendar: cal, Expires: s.o.Now().Add(ttl).UTC()}
	s.channels[c.ID] = c
	uri := "https://www.googleapis.com/calendar/v3/calendars/" + url.PathEscape(cal) + "/events?alt=json"
	if cal == "" {
		uri = "https://www.googleapis.com/calendar/v3/users/me/calendarList?alt=json"
	}
	writeJSON(w, map[string]any{"kind": "api#channel", "id": c.ID, "resourceId": c.ResourceID, "resourceUri": uri, "token": c.Token,
		"expiration": strconv.FormatInt(c.Expires.UnixMilli(), 10)})
}

func (s *Server) stop(w http.ResponseWriter, body []byte) {
	var req struct {
		ID         string `json:"id"`
		ResourceID string `json:"resourceId"`
	}
	_ = json.Unmarshal(body, &req)
	c := s.channels[req.ID]
	if c == nil || c.ResourceID != req.ResourceID {
		writeErr(w, http.StatusNotFound, "notFound", "Channel '"+req.ID+"' not found for project")
		return
	}
	delete(s.channels, req.ID)
	w.WriteHeader(http.StatusNoContent)
}

// freeBusy answers busy time from one-off events and exceptions (series
// are not expanded by this fake).
func (s *Server) freeBusy(w http.ResponseWriter, body []byte) {
	var req struct {
		TimeMin string `json:"timeMin"`
		TimeMax string `json:"timeMax"`
		Items   []struct {
			ID string `json:"id"`
		} `json:"items"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "parseError", "Parse Error")
		return
	}
	minT, _ := time.Parse(time.RFC3339, req.TimeMin)
	maxT, _ := time.Parse(time.RFC3339, req.TimeMax)
	cals := map[string]any{}
	for _, it := range req.Items {
		if _, ok := s.events[it.ID]; !ok {
			cals[it.ID] = map[string]any{"busy": []any{}, "errors": []map[string]string{{"domain": "global", "reason": "notFound"}}}
			continue
		}
		busy := []map[string]string{}
		for _, e := range s.sorted(it.ID) {
			if e.Status == "cancelled" || e.Transparency == "transparent" || len(e.Recurrence) > 0 || e.Start == nil {
				continue
			}
			st, en := e.Start.instant(), e.End.instant()
			if st.Before(maxT) && en.After(minT) {
				busy = append(busy, map[string]string{"start": st.UTC().Format(time.RFC3339), "end": en.UTC().Format(time.RFC3339)})
			}
		}
		cals[it.ID] = map[string]any{"busy": busy}
	}
	writeJSON(w, map[string]any{"kind": "calendar#freeBusy", "timeMin": req.TimeMin, "timeMax": req.TimeMax, "calendars": cals})
}
