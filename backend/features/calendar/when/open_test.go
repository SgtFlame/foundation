package when

import (
	"testing"
	"time"
)

func mustT(t *testing.T, s string) time.Time {
	t.Helper()
	v, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestOpenSlotsRoundRobin(t *testing.T) {
	ny := WorkingHours{Zone: "America/New_York", Days: map[string][]Span{"mon": {{Start: "09:00", End: "11:00"}}}}
	slots, err := OpenSlots(OpenArgs{
		People: []Person{
			{ID: "ana", Hours: ny, Busy: []Interval{{Start: mustT(t, "2027-03-01T14:00:00Z"), End: mustT(t, "2027-03-01T14:30:00Z")}}},
			{ID: "bo", Hours: ny},
		},
		Duration: 30 * time.Minute, Step: 30 * time.Minute,
		Window: Window{From: mustT(t, "2027-03-01T00:00:00Z"), To: mustT(t, "2027-03-02T00:00:00Z")},
		Load:   map[string]int{"ana": 0, "bo": 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	// 09:00-11:00 New York (EST, UTC-5) is 14:00-16:00 UTC: four half hours
	if len(slots) != 4 {
		t.Fatalf("slots: %+v", slots)
	}
	if slots[0].Person != "bo" || len(slots[0].Free) != 1 {
		t.Fatalf("ana is busy at 14:00, so bo gets it: %+v", slots[0])
	}
	if slots[1].Person != "ana" || len(slots[1].Free) != 2 {
		t.Fatalf("both free, ana has fewer bookings: %+v", slots[1])
	}
	if slots[1].Local != "2027-03-01T09:30:00" || slots[1].Zone != "America/New_York" {
		t.Fatalf("local time: %+v", slots[1])
	}
}

func TestOpenSlotsAcrossDaylightSaving(t *testing.T) {
	// New York moves to EDT on Sunday 14 March 2027: 09:00 is 14:00 UTC on
	// Friday and 13:00 UTC on Monday
	ny := WorkingHours{Zone: "America/New_York", Days: map[string][]Span{"fri": {{Start: "09:00", End: "09:30"}}, "mon": {{Start: "09:00", End: "09:30"}}}}
	slots, err := OpenSlots(OpenArgs{
		People:   []Person{{ID: "ana", Hours: ny}},
		Duration: 30 * time.Minute,
		Window:   Window{From: mustT(t, "2027-03-12T00:00:00Z"), To: mustT(t, "2027-03-16T00:00:00Z")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(slots) != 2 || slots[0].Start != "2027-03-12T14:00:00Z" || slots[1].Start != "2027-03-15T13:00:00Z" {
		t.Fatalf("slots across the change: %+v", slots)
	}
	if slots[0].Local != "2027-03-12T09:00:00" || slots[1].Local != "2027-03-15T09:00:00" {
		t.Fatalf("both at 09:00 in New York: %+v", slots)
	}
}

func TestOpenSlotsDayLimitAndBuffers(t *testing.T) {
	utc := WorkingHours{Zone: "UTC", Days: map[string][]Span{"mon": {{Start: "09:00", End: "12:00"}}}}
	slots, err := OpenSlots(OpenArgs{
		People:   []Person{{ID: "ana", Hours: utc, Busy: []Interval{{Start: mustT(t, "2027-03-01T10:00:00Z"), End: mustT(t, "2027-03-01T10:30:00Z")}}}},
		Duration: 30 * time.Minute, After: 15 * time.Minute, Before: 15 * time.Minute,
		Window: Window{From: mustT(t, "2027-03-01T00:00:00Z"), To: mustT(t, "2027-03-02T00:00:00Z")},
	})
	if err != nil {
		t.Fatal(err)
	}
	var starts []string
	for _, s := range slots {
		starts = append(starts, s.Start[11:16])
	}
	// 09:30 and 10:30 touch the busy half hour within the buffers
	if len(starts) != 3 || starts[0] != "09:00" || starts[1] != "11:00" {
		t.Fatalf("buffers: %v", starts)
	}
	limited, err := OpenSlots(OpenArgs{
		People:   []Person{{ID: "ana", Hours: utc}},
		Duration: 30 * time.Minute, DayLimit: 2,
		Booked: []Booked{{Person: "ana", Start: "2027-03-01T09:00:00Z"}, {Person: "ana", Start: "2027-03-01T11:00:00Z"}},
		Window: Window{From: mustT(t, "2027-03-01T00:00:00Z"), To: mustT(t, "2027-03-02T00:00:00Z")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(limited) != 0 {
		t.Fatalf("two bookings that day already: %+v", limited)
	}
}
