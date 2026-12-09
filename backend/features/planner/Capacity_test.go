package planner

import (
	"reflect"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/calendar/when"
)

// Forge 47d-1: working hours less busy time, and the blocks planned in it,
// per week and per day in the person's zone.
func TestCapacity(t *testing.T) {
	nineToFive := Week{}
	for _, d := range []string{"mon", "tue", "wed", "thu", "fri"} {
		nineToFive[d] = workSpan()
	}
	in := CapacityInput{
		Profile: Profile{Zone: "America/Chicago", WorkingHours: nineToFive},
		Busy: []Busy{
			{Start: at(0, 10, 0), End: at(0, 11, 0), Meeting: true}, // an hour on Monday
			{Start: at(1, 0, 0), End: at(2, 0, 0)},                   // Tuesday off: 8 hours of work
			{Start: at(0, 18, 0), End: at(0, 19, 0), Meeting: true}, // after hours: not counted
		},
		Blocks: []Block{
			{Task: "a", Start: at(0, 13, 0), End: at(0, 15, 0)},
			{Task: "b", Start: at(2, 9, 0), End: at(2, 12, 0)},
			{Task: "c", Start: at(7, 9, 0), End: at(7, 10, 30)}, // next week
		},
		From: at(0, 0, 0),
		To:   at(14, 0, 0),
	}
	got, err := Capacity(in)
	if err != nil {
		t.Fatal(err)
	}
	want := []Load{
		{Start: "2026-12-07", Work: 2400, Busy: 540, Available: 1860, Planned: 300, Percent: 16},
		{Start: "2026-12-14", Work: 2400, Busy: 0, Available: 2400, Planned: 90, Percent: 4},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("weeks:\n got %+v\nwant %+v", got, want)
	}

	// work the plan left out counts in its due date's week, or the first
	// when it has none or is overdue; after the window, not at all
	in.Unplaced = []Unplaced{{Task: "d", Minutes: 2000, Due: "2026-12-11"}, {Task: "e", Minutes: 60}, {Task: "f", Minutes: 30, Due: "2026-12-16"}, {Task: "g", Minutes: 999, Due: "2027-01-05"}}
	got, _ = Capacity(in)
	if len(got) != 2 || got[0].Unplaced != 2060 || got[0].Percent != 127 || got[1].Unplaced != 30 || got[1].Percent != 5 {
		t.Errorf("unplaced work: %+v", got)
	}
	in.Unplaced = nil

	// by day, from Wednesday noon: Wednesday counts its afternoon only
	in.Bucket, in.From, in.To = "day", at(2, 12, 0), at(4, 0, 0)
	got, _ = Capacity(in)
	want = []Load{
		{Start: "2026-12-09", Work: 300, Available: 300},
		{Start: "2026-12-10", Work: 480, Available: 480},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("days:\n got %+v\nwant %+v", got, want)
	}

	// planned with nothing available
	got, _ = Capacity(CapacityInput{Profile: in.Profile, Blocks: []Block{{Task: "x", Start: at(5, 10, 0), End: at(5, 11, 0)}}, From: at(5, 0, 0), To: at(6, 0, 0), Bucket: "day"})
	if len(got) != 1 || got[0].Percent != 999 || got[0].Planned != 60 {
		t.Errorf("a Saturday block: %+v", got)
	}
	if got, _ := Capacity(CapacityInput{From: at(1, 0, 0), To: at(1, 0, 0)}); len(got) != 0 {
		t.Errorf("an empty window: %+v", got)
	}
	_ = time.Hour
}

func workSpan() []when.Span { return []when.Span{{Start: "09:00", End: "17:00"}} }
