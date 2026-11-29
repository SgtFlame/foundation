package google

import (
	"fmt"
	"strings"
	"time"

	"github.com/SgtFlame/foundation/backend/features/calendar"
	"github.com/SgtFlame/foundation/backend/features/calendar/when"
)

// The Google Calendar API's shapes (v3, events and calendarList
// resources) and their mapping to calendar.events@1's.

// gTime is an event's start, end or originalStartTime.
type gTime struct {
	Date     string `json:"date,omitempty"`
	DateTime string `json:"dateTime,omitempty"`
	TimeZone string `json:"timeZone,omitempty"`
}

type gPerson struct {
	Email       string `json:"email,omitempty"`
	DisplayName string `json:"displayName,omitempty"`
	Self        bool   `json:"self,omitempty"`
}

type gAttendee struct {
	Email          string `json:"email,omitempty"`
	DisplayName    string `json:"displayName,omitempty"`
	ResponseStatus string `json:"responseStatus,omitempty"`
	Optional       bool   `json:"optional,omitempty"`
	Organizer      bool   `json:"organizer,omitempty"`
	Self           bool   `json:"self,omitempty"`
	Comment        string `json:"comment,omitempty"`
}

type gEntryPoint struct {
	EntryPointType string `json:"entryPointType,omitempty"`
	URI            string `json:"uri,omitempty"`
}

type gConference struct {
	EntryPoints []gEntryPoint `json:"entryPoints,omitempty"`
}

// gEvent is an event resource.
type gEvent struct {
	ID                string       `json:"id,omitempty"`
	Etag              string       `json:"etag,omitempty"`
	Status            string       `json:"status,omitempty"`
	HTMLLink          string       `json:"htmlLink,omitempty"`
	Updated           string       `json:"updated,omitempty"`
	Summary           string       `json:"summary,omitempty"`
	Description       string       `json:"description,omitempty"`
	Location          string       `json:"location,omitempty"`
	Organizer         *gPerson     `json:"organizer,omitempty"`
	Start             *gTime       `json:"start,omitempty"`
	End               *gTime       `json:"end,omitempty"`
	Recurrence        []string     `json:"recurrence,omitempty"`
	RecurringEventID  string       `json:"recurringEventId,omitempty"`
	OriginalStartTime *gTime       `json:"originalStartTime,omitempty"`
	Transparency      string       `json:"transparency,omitempty"`
	ICalUID           string       `json:"iCalUID,omitempty"`
	Sequence          int          `json:"sequence,omitempty"`
	Attendees         []gAttendee  `json:"attendees,omitempty"`
	HangoutLink       string       `json:"hangoutLink,omitempty"`
	ConferenceData    *gConference `json:"conferenceData,omitempty"`
}

// gCalendar is a calendarList entry.
type gCalendar struct {
	ID              string `json:"id"`
	Summary         string `json:"summary,omitempty"`
	SummaryOverride string `json:"summaryOverride,omitempty"`
	BackgroundColor string `json:"backgroundColor,omitempty"`
	TimeZone        string `json:"timeZone,omitempty"`
	AccessRole      string `json:"accessRole,omitempty"` // freeBusyReader, reader, writer, owner
	Primary         bool   `json:"primary,omitempty"`
	Deleted         bool   `json:"deleted,omitempty"`
}

const localLayout = "2006-01-02T15:04:05"

// zoned reads a Google time: a date, or a dateTime in its timeZone (the
// calendar's zone when it names none).
func zoned(t *gTime, calZone string) (when.Zoned, error) {
	if t == nil {
		return when.Zoned{}, fmt.Errorf("no time")
	}
	if t.Date != "" {
		return when.Zoned{Date: t.Date}, nil
	}
	at, err := time.Parse(time.RFC3339, t.DateTime)
	if err != nil {
		return when.Zoned{}, fmt.Errorf("the time %q is not readable", t.DateTime)
	}
	zone := t.TimeZone
	if zone == "" {
		zone = calZone
	}
	if z, ok := when.IANA(zone); ok {
		zone = z
	} else {
		zone = "UTC"
	}
	loc, err := when.Location(zone)
	if err != nil {
		loc, zone = time.UTC, "UTC"
	}
	return when.Zoned{Local: at.In(loc).Format(localLayout), Zone: zone}, nil
}

// gtime writes a zoned time as Google takes it.
func gtime(z when.Zoned) (*gTime, error) {
	if z.Date != "" {
		return &gTime{Date: z.Date}, nil
	}
	at, err := when.ZonedInstant(z)
	if err != nil {
		return nil, err
	}
	zone := z.Zone
	if zone == "" {
		zone = "UTC"
	}
	loc, err := when.Location(zone)
	if err != nil {
		return nil, err
	}
	return &gTime{DateTime: at.In(loc).Format(time.RFC3339), TimeZone: zone}, nil
}

// recurrenceID is an exception's original start as the contract writes a
// recurrence id: a date, or the instant in UTC.
func recurrenceID(t *gTime) string {
	if t == nil {
		return ""
	}
	if t.Date != "" {
		return t.Date
	}
	at, err := time.Parse(time.RFC3339, t.DateTime)
	if err != nil {
		return ""
	}
	return at.UTC().Format(time.RFC3339)
}

// instanceID is the id Google gives an occurrence of a series:
// <series>_<original start> (20261109T140000Z, or 20261109 for a date).
func instanceID(series, rid string) string {
	if len(rid) == 10 {
		return series + "_" + strings.ReplaceAll(rid, "-", "")
	}
	at, err := time.Parse(time.RFC3339, rid)
	if err != nil {
		return series + "_" + rid
	}
	return series + "_" + at.UTC().Format("20060102T150405Z")
}

// Recurrence lines (RFC 5545 RRULE, RDATE, EXDATE as Google keeps them in
// recurrence): read with these few rules rather than an .ics parser, since
// they are single lines of the API's JSON.
func recurrence(lines []string) *when.Recurrence {
	r := &when.Recurrence{}
	for _, line := range lines {
		name, value, ok := strings.Cut(strings.TrimSpace(line), ":")
		if !ok {
			continue
		}
		params := strings.Split(name, ";")
		switch strings.ToUpper(params[0]) {
		case "RRULE":
			r.RRule = value
		case "RDATE", "EXDATE":
			ds := dates(params[1:], value)
			if strings.EqualFold(params[0], "RDATE") {
				r.RDate = append(r.RDate, ds...)
			} else {
				r.ExDate = append(r.ExDate, ds...)
			}
		}
	}
	if r.Empty() && len(r.ExDate) == 0 {
		return nil
	}
	return r
}

func dates(params []string, value string) []string {
	zone, allDay := "UTC", false
	for _, p := range params {
		k, v, _ := strings.Cut(p, "=")
		switch strings.ToUpper(k) {
		case "TZID":
			zone = v
		case "VALUE":
			allDay = strings.EqualFold(v, "DATE")
		}
	}
	loc, err := when.Location(zone)
	if err != nil {
		loc = time.UTC
	}
	var out []string
	for _, v := range strings.Split(value, ",") {
		v = strings.TrimSpace(v)
		switch {
		case v == "" || strings.Contains(v, "/"):
		case allDay || len(v) == 8:
			if t, err := time.Parse("20060102", v); err == nil {
				out = append(out, t.Format(when.DateLayout))
			}
		case strings.HasSuffix(v, "Z"):
			if t, err := time.Parse("20060102T150405Z", v); err == nil {
				out = append(out, t.UTC().Format(time.RFC3339))
			}
		default:
			if t, err := time.ParseInLocation("20060102T150405", v, loc); err == nil {
				out = append(out, t.UTC().Format(time.RFC3339))
			}
		}
	}
	return out
}

// lines writes a recurrence as Google's recurrence lines.
func lines(r *when.Recurrence) []string {
	if r == nil {
		return nil
	}
	var out []string
	if r.RRule != "" {
		out = append(out, "RRULE:"+strings.TrimPrefix(strings.TrimSpace(r.RRule), "RRULE:"))
	}
	add := func(name string, ds []string) {
		for _, d := range ds {
			if len(d) == 10 {
				out = append(out, name+";VALUE=DATE:"+strings.ReplaceAll(d, "-", ""))
			} else if t, err := time.Parse(time.RFC3339, d); err == nil {
				out = append(out, name+":"+t.UTC().Format("20060102T150405Z"))
			}
		}
	}
	add("RDATE", r.RDate)
	add("EXDATE", r.ExDate)
	return out
}

var responses = map[string]string{"needsAction": calendar.NeedsAction, "accepted": calendar.Accepted, "tentative": calendar.Tentative, "declined": calendar.Declined}

// toEvent maps an event resource to the contract's event.
func toEvent(g gEvent, cal, calZone string) (calendar.Event, error) {
	ev := calendar.Event{ID: g.ID, Etag: g.Etag, Calendar: cal, Title: g.Summary, Status: g.Status, Transparency: g.Transparency,
		Location: g.Location, Description: g.Description, URL: g.HTMLLink, ICalUID: g.ICalUID, Sequence: g.Sequence, Updated: g.Updated}
	if ev.Transparency == "" {
		ev.Transparency = calendar.Opaque
	}
	if strings.Contains(g.Description, "</") || strings.Contains(g.Description, "<br") {
		ev.DescriptionHTML = g.Description
	}
	if g.RecurringEventID != "" {
		ev.SeriesID = g.RecurringEventID
		ev.RecurrenceID = recurrenceID(g.OriginalStartTime)
	}
	if g.Start == nil && g.Status == calendar.StatusCancelled && g.OriginalStartTime != nil {
		// A cancelled occurrence comes with no times of its own.
		g.Start, g.End = g.OriginalStartTime, g.OriginalStartTime
	}
	var err error
	if ev.Start, err = zoned(g.Start, calZone); err != nil {
		return ev, fmt.Errorf("event %s: start: %v", g.ID, err)
	}
	if ev.End, err = zoned(g.End, calZone); err != nil {
		return ev, fmt.Errorf("event %s: end: %v", g.ID, err)
	}
	ev.Recurrence = recurrence(g.Recurrence)
	if g.Organizer != nil && g.Organizer.Email != "" {
		ev.Organizer = &calendar.Person{Email: g.Organizer.Email, Name: g.Organizer.DisplayName}
	}
	for _, a := range g.Attendees {
		resp := responses[a.ResponseStatus]
		if resp == "" {
			resp = calendar.NeedsAction
		}
		ev.Attendees = append(ev.Attendees, calendar.Attendee{Email: a.Email, Name: a.DisplayName, Response: resp, Optional: a.Optional, Organizer: a.Organizer, Comment: a.Comment})
	}
	ev.VideoLink = g.HangoutLink
	if g.ConferenceData != nil {
		for _, ep := range g.ConferenceData.EntryPoints {
			if ep.EntryPointType == "video" && ep.URI != "" {
				ev.VideoLink = ep.URI
				break
			}
		}
	}
	return ev, nil
}

// fromEvent maps the contract's event to the fields Google takes on
// insert and update (never its id, etag, links or conference data).
func fromEvent(ev calendar.Event) (gEvent, error) {
	g := gEvent{Summary: ev.Title, Description: ev.Description, Location: ev.Location, Status: ev.Status, Transparency: ev.Transparency, Sequence: ev.Sequence}
	if g.Description == "" && ev.DescriptionHTML != "" {
		g.Description = ev.DescriptionHTML
	}
	var err error
	if g.Start, err = gtime(ev.Start); err != nil {
		return g, err
	}
	if g.End, err = gtime(ev.End); err != nil {
		return g, err
	}
	g.Recurrence = lines(ev.Recurrence)
	if ev.Organizer != nil {
		g.Organizer = &gPerson{Email: ev.Organizer.Email, DisplayName: ev.Organizer.Name}
	}
	for _, a := range ev.Attendees {
		resp := a.Response
		if resp == "" || resp == calendar.Delegated {
			resp = "needsAction"
		}
		g.Attendees = append(g.Attendees, gAttendee{Email: a.Email, DisplayName: a.Name, ResponseStatus: resp, Optional: a.Optional, Organizer: a.Organizer, Comment: a.Comment})
	}
	return g, nil
}

// toCalendar maps a calendarList entry.
func toCalendar(g gCalendar) calendar.Calendar {
	c := calendar.Calendar{ID: g.ID, Name: g.SummaryOverride, Color: g.BackgroundColor, Primary: g.Primary}
	if c.Name == "" {
		c.Name = g.Summary
	}
	if c.Name == "" {
		c.Name = g.ID
	}
	if z, ok := when.IANA(g.TimeZone); ok {
		c.Zone = z
	}
	switch g.AccessRole {
	case "owner":
		c.Access = "owner"
	case "writer":
		c.Access = "writer"
	case "reader":
		c.Access = "reader"
	default:
		c.Access = "freeBusy"
	}
	return c
}
