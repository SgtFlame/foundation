package microsoft

import (
	"fmt"
	"strings"
	"time"

	"github.com/SgtFlame/foundation/backend/features/calendar"
	"github.com/SgtFlame/foundation/backend/features/calendar/when"
)

// Microsoft Graph's shapes (v1.0 event and calendar resources) and their
// mapping to calendar.events@1's. Reads ask for UTC times and text bodies
// (Prefer: outlook.timezone="UTC", outlook.body-content-type="text"), so
// an event's zone comes from originalStartTimeZone, or for a series from
// its recurrence's recurrenceTimeZone.

// DateTimeZone is a dateTimeTimeZone.
type DateTimeZone struct {
	DateTime string `json:"dateTime"`
	TimeZone string `json:"timeZone"`
}

// EmailAddress is an emailAddress.
type EmailAddress struct {
	Name    string `json:"name,omitempty"`
	Address string `json:"address,omitempty"`
}

// Recipient is an organizer.
type Recipient struct {
	EmailAddress EmailAddress `json:"emailAddress"`
}

// ResponseStatus is an attendee's or the account's answer.
type ResponseStatus struct {
	Response string `json:"response,omitempty"` // none, organizer, tentativelyAccepted, accepted, declined, notResponded
	Time     string `json:"time,omitempty"`
}

// Attendee is an attendee.
type Attendee struct {
	Type         string          `json:"type,omitempty"` // required, optional, resource
	Status       *ResponseStatus `json:"status,omitempty"`
	EmailAddress EmailAddress    `json:"emailAddress"`
}

// Body is an itemBody.
type Body struct {
	ContentType string `json:"contentType"` // text, html
	Content     string `json:"content"`
}

// Location is a location (its name only).
type Location struct {
	DisplayName string `json:"displayName,omitempty"`
}

// OnlineMeeting is an onlineMeetingInfo (its join link only).
type OnlineMeeting struct {
	JoinURL string `json:"joinUrl,omitempty"`
}

// Removed marks an item a delta reports deleted.
type Removed struct {
	Reason string `json:"reason"`
}

// Event is an event resource, as read and (with the read-only fields
// left empty) as written.
type Event struct {
	ID                    string          `json:"id,omitempty"`
	Etag                  string          `json:"@odata.etag,omitempty"`
	Removed               *Removed        `json:"@removed,omitempty"`
	Type                  string          `json:"type,omitempty"` // singleInstance, occurrence, exception, seriesMaster
	SeriesMasterID        string          `json:"seriesMasterId,omitempty"`
	OriginalStart         string          `json:"originalStart,omitempty"`
	OriginalStartTimeZone string          `json:"originalStartTimeZone,omitempty"`
	OriginalEndTimeZone   string          `json:"originalEndTimeZone,omitempty"`
	TransactionID         string          `json:"transactionId,omitempty"`
	ICalUID               string          `json:"iCalUId,omitempty"`
	Subject               string          `json:"subject,omitempty"`
	Body                  *Body           `json:"body,omitempty"`
	Start                 *DateTimeZone   `json:"start,omitempty"`
	End                   *DateTimeZone   `json:"end,omitempty"`
	IsAllDay              bool            `json:"isAllDay,omitempty"`
	IsCancelled           bool            `json:"isCancelled,omitempty"`
	IsOrganizer           bool            `json:"isOrganizer,omitempty"`
	ShowAs                string          `json:"showAs,omitempty"` // free, tentative, busy, oof, workingElsewhere, unknown
	Location              *Location       `json:"location,omitempty"`
	Organizer             *Recipient      `json:"organizer,omitempty"`
	Attendees             []Attendee      `json:"attendees,omitempty"`
	ResponseStatus        *ResponseStatus `json:"responseStatus,omitempty"`
	Recurrence            *Recurrence     `json:"recurrence,omitempty"`
	CancelledOccurrences  []string        `json:"cancelledOccurrences,omitempty"`
	WebLink               string          `json:"webLink,omitempty"`
	OnlineMeeting         *OnlineMeeting  `json:"onlineMeeting,omitempty"`
	LastModified          string          `json:"lastModifiedDateTime,omitempty"`
}

// Calendar is a calendar resource.
type Calendar struct {
	ID                string        `json:"id"`
	Name              string        `json:"name,omitempty"`
	HexColor          string        `json:"hexColor,omitempty"`
	IsDefaultCalendar bool          `json:"isDefaultCalendar,omitempty"`
	CanEdit           bool          `json:"canEdit,omitempty"`
	Owner             *EmailAddress `json:"owner,omitempty"`
}

// graphLayout reads Graph's dateTime (seven fraction digits, no offset).
const graphLayout = "2006-01-02T15:04:05.9999999"

const localLayout = "2006-01-02T15:04:05"

// parseUTC reads a dateTimeTimeZone Graph gave in UTC (or another zone it
// names).
func parseUTC(t *DateTimeZone) (time.Time, error) {
	if t == nil {
		return time.Time{}, fmt.Errorf("no time")
	}
	loc := time.UTC
	if t.TimeZone != "" && t.TimeZone != "UTC" {
		if l, err := when.Location(t.TimeZone); err == nil {
			loc = l
		}
	}
	at, err := time.ParseInLocation(graphLayout, t.DateTime, loc)
	if err != nil {
		return time.Time{}, fmt.Errorf("the time %q is not readable", t.DateTime)
	}
	return at, nil
}

// zoneOf is an IANA zone for a zone name Graph wrote (Windows or IANA),
// UTC when it is none or unknown ("Customized Time Zone").
func zoneOf(names ...string) string {
	for _, n := range names {
		if n == "" || strings.HasPrefix(n, "tzone://") {
			continue
		}
		if z, ok := when.IANA(n); ok {
			return z
		}
	}
	return "UTC"
}

// zoned reads a start or end: a date for an all-day event (Graph writes
// it at midnight), else the instant in the event's zone.
func zoned(t *DateTimeZone, allDay bool, zone string) (when.Zoned, error) {
	if t == nil {
		return when.Zoned{}, fmt.Errorf("no time")
	}
	if allDay {
		if len(t.DateTime) < 10 {
			return when.Zoned{}, fmt.Errorf("the date %q is not readable", t.DateTime)
		}
		return when.Zoned{Date: t.DateTime[:10]}, nil
	}
	at, err := parseUTC(t)
	if err != nil {
		return when.Zoned{}, err
	}
	loc, err := when.Location(zone)
	if err != nil {
		loc, zone = time.UTC, "UTC"
	}
	return when.Zoned{Local: at.In(loc).Format(localLayout), Zone: zone}, nil
}

// graphTime writes a zoned time as Graph takes it: the local time in its
// zone's Windows name (the IANA name when it has none).
func graphTime(z when.Zoned) (*DateTimeZone, error) {
	if z.Date != "" {
		return &DateTimeZone{DateTime: z.Date + "T00:00:00", TimeZone: "UTC"}, nil
	}
	if _, err := when.ZonedInstant(z); err != nil {
		return nil, err
	}
	l, err := when.ParseLocal(z.Local)
	if err != nil {
		return nil, err
	}
	return &DateTimeZone{DateTime: l.Format(localLayout), TimeZone: windows(z.Zone)}, nil
}

func windows(zone string) string {
	if w, ok := when.Windows(zone); ok {
		return w
	}
	if zone == "" {
		return "UTC"
	}
	return zone
}

// recurrenceID is an exception's original start as the contract writes a
// recurrence id: a date for an all-day series, else the instant in UTC.
func recurrenceID(originalStart string, allDay bool) string {
	at, err := time.Parse(time.RFC3339Nano, originalStart)
	if err != nil {
		if len(originalStart) >= 10 && allDay {
			return originalStart[:10]
		}
		return ""
	}
	if allDay {
		return at.UTC().Format(when.DateLayout)
	}
	return at.UTC().Format(time.RFC3339)
}

// exdates turns a master's cancelledOccurrences (OID.<master>.<date>)
// into the contract's EXDATEs: the date for an all-day series, else that
// day's start in the series' zone, in UTC.
func exdates(m Event, start when.Zoned) []string {
	var out []string
	for _, oid := range m.CancelledOccurrences {
		i := strings.LastIndex(oid, ".")
		if i < 0 {
			continue
		}
		d, err := time.Parse(when.DateLayout, oid[i+1:])
		if err != nil {
			continue
		}
		if start.Date != "" {
			out = append(out, d.Format(when.DateLayout))
			continue
		}
		l, err := when.ParseLocal(start.Local)
		if err != nil {
			continue
		}
		local := time.Date(d.Year(), d.Month(), d.Day(), l.Hour(), l.Minute(), l.Second(), 0, time.UTC)
		at, err := when.ZonedInstant(when.Zoned{Local: local.Format(localLayout), Zone: start.Zone})
		if err != nil {
			continue
		}
		out = append(out, at.UTC().Format(time.RFC3339))
	}
	return out
}

var responses = map[string]string{
	"none": calendar.NeedsAction, "notResponded": calendar.NeedsAction, "organizer": calendar.Accepted,
	"accepted": calendar.Accepted, "tentativelyAccepted": calendar.Tentative, "declined": calendar.Declined,
}

// toEvent maps an event resource to the contract's event.
func toEvent(m Event, cal string) (calendar.Event, error) {
	ev := calendar.Event{ID: m.ID, Etag: m.Etag, Calendar: cal, Title: m.Subject, URL: m.WebLink, ICalUID: m.ICalUID, Updated: m.LastModified}
	if m.Location != nil {
		ev.Location = m.Location.DisplayName
	}
	if m.Body != nil {
		if strings.EqualFold(m.Body.ContentType, "html") {
			ev.DescriptionHTML = m.Body.Content
		} else {
			ev.Description = m.Body.Content
		}
	}
	switch {
	case m.IsCancelled:
		ev.Status = calendar.StatusCancelled
	case m.ShowAs == "tentative":
		ev.Status = calendar.StatusTentative
	default:
		ev.Status = calendar.StatusConfirmed
	}
	ev.Transparency = calendar.Opaque
	if m.ShowAs == "free" {
		ev.Transparency = calendar.Transparent
	}
	zone := zoneOf(m.OriginalStartTimeZone)
	if m.Recurrence != nil {
		zone = zoneOf(m.Recurrence.Range.RecurrenceTimeZone, m.OriginalStartTimeZone)
	}
	var err error
	if ev.Start, err = zoned(m.Start, m.IsAllDay, zone); err != nil {
		return ev, fmt.Errorf("event %s: start: %v", m.ID, err)
	}
	endZone := zone
	if m.OriginalEndTimeZone != "" && m.Recurrence == nil {
		endZone = zoneOf(m.OriginalEndTimeZone, m.OriginalStartTimeZone)
	}
	if ev.End, err = zoned(m.End, m.IsAllDay, endZone); err != nil {
		return ev, fmt.Errorf("event %s: end: %v", m.ID, err)
	}
	if m.Type == "occurrence" || m.Type == "exception" {
		ev.SeriesID = m.SeriesMasterID
		ev.RecurrenceID = recurrenceID(m.OriginalStart, m.IsAllDay)
	}
	if m.Recurrence != nil {
		rule, err := FromPattern(*m.Recurrence, ev.Start)
		if err != nil {
			return ev, fmt.Errorf("event %s: recurrence: %v", m.ID, err)
		}
		ev.Recurrence = &when.Recurrence{RRule: rule, ExDate: exdates(m, ev.Start)}
	}
	if m.Organizer != nil && m.Organizer.EmailAddress.Address != "" {
		ev.Organizer = &calendar.Person{Email: m.Organizer.EmailAddress.Address, Name: m.Organizer.EmailAddress.Name}
	}
	for _, a := range m.Attendees {
		resp := calendar.NeedsAction
		if a.Status != nil {
			if r, ok := responses[a.Status.Response]; ok {
				resp = r
			}
		}
		at := calendar.Attendee{Email: a.EmailAddress.Address, Name: a.EmailAddress.Name, Response: resp, Optional: a.Type == "optional"}
		if ev.Organizer != nil && strings.EqualFold(at.Email, ev.Organizer.Email) {
			at.Organizer = true
		}
		ev.Attendees = append(ev.Attendees, at)
	}
	if m.OnlineMeeting != nil {
		ev.VideoLink = m.OnlineMeeting.JoinURL
	}
	return ev, nil
}

// fromEvent maps the contract's event to what Graph takes on create and
// update: never the organizer (the calendar's owner is) or answers (only
// accept, tentativelyAccept and decline set them), nor extra dates, which
// Graph cannot keep.
func fromEvent(ev calendar.Event) (Event, error) {
	m := Event{Subject: ev.Title, IsAllDay: ev.AllDay(), ShowAs: "busy"}
	switch {
	case ev.Transparency == calendar.Transparent:
		m.ShowAs = "free"
	case ev.Status == calendar.StatusTentative:
		m.ShowAs = "tentative"
	}
	switch {
	case ev.Description != "":
		m.Body = &Body{ContentType: "text", Content: ev.Description}
	case ev.DescriptionHTML != "":
		m.Body = &Body{ContentType: "html", Content: ev.DescriptionHTML}
	}
	if ev.Location != "" {
		m.Location = &Location{DisplayName: ev.Location}
	}
	var err error
	if m.Start, err = graphTime(ev.Start); err != nil {
		return m, fmt.Errorf("start: %v", err)
	}
	if m.End, err = graphTime(ev.End); err != nil {
		return m, fmt.Errorf("end: %v", err)
	}
	if ev.AllDay() != ev.End.AllDay() {
		return m, fmt.Errorf("an all-day event starts and ends on dates")
	}
	if r := ev.Recurrence; r != nil && (r.RRule != "" || len(r.RDate) > 0) {
		if len(r.RDate) > 0 {
			return m, fmt.Errorf("Microsoft Graph keeps no extra dates (RDATE) on a series")
		}
		p, err := ToPattern(r.RRule, ev.Start, windows(ev.Start.Zone))
		if err != nil {
			return m, err
		}
		if ev.AllDay() {
			p.Range.RecurrenceTimeZone = "UTC"
		}
		m.Recurrence = &p
	}
	for _, a := range ev.Attendees {
		if ev.Organizer != nil && strings.EqualFold(a.Email, ev.Organizer.Email) && a.Organizer {
			continue
		}
		t := "required"
		if a.Optional {
			t = "optional"
		}
		m.Attendees = append(m.Attendees, Attendee{Type: t, EmailAddress: EmailAddress{Address: a.Email, Name: a.Name}})
	}
	return m, nil
}

// toCalendar maps a calendar: the account's own are owner (or writer when
// it may only edit), another's it may not edit reader.
func toCalendar(c Calendar, self string) calendar.Calendar {
	out := calendar.Calendar{ID: c.ID, Name: c.Name, Primary: c.IsDefaultCalendar}
	if out.Name == "" {
		out.Name = c.ID
	}
	if strings.HasPrefix(c.HexColor, "#") {
		out.Color = c.HexColor
	}
	own := c.Owner == nil || self == "" || strings.EqualFold(c.Owner.Address, self)
	switch {
	case c.CanEdit && own:
		out.Access = "owner"
	case c.CanEdit:
		out.Access = "writer"
	default:
		out.Access = "reader"
	}
	return out
}
