package planner

import (
	"fmt"
	"math/rand"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/calendar/when"
)

// Monday 2026-12-07, 08:00 in Chicago.
var chicago, _ = time.LoadLocation("America/Chicago")
var monday = time.Date(2026, 12, 7, 8, 0, 0, 0, chicago)

func at(day, hour, minute int) time.Time {
	return time.Date(2026, 12, 7+day, hour, minute, 0, 0, chicago).UTC()
}

func ip(n int) *int { return &n }

func profile() Profile {
	return Profile{Zone: "America/Chicago", PlanDays: 7}
}

func planOf(t *testing.T, in Input) Output {
	t.Helper()
	out, err := Plan(in)
	if err != nil {
		t.Fatal(err)
	}
	checkPlan(t, in, out)
	return out
}

func task(out Output, id string) TaskPlan {
	for _, tp := range out.Tasks {
		if tp.Task == id {
			return tp
		}
	}
	return TaskPlan{}
}

func blocks(out Output, id string) []Block {
	var bs []Block
	for _, b := range out.Blocks {
		if b.Task == id {
			bs = append(bs, b)
		}
	}
	return bs
}

func hasReason(tp TaskPlan, part string) bool {
	for _, r := range tp.Reasons {
		if strings.Contains(r, part) {
			return true
		}
	}
	return false
}

// checkPlan holds for every plan: no overlaps (with breaks), inside the
// task's hours, outside busy time, after blockers, on the grid, and
// planned minutes adding up.
func checkPlan(t *testing.T, in Input, out Output) {
	t.Helper()
	brk := time.Duration(intOr(in.Profile.BreakMinutes, DefaultBreak)) * time.Minute
	for i, a := range out.Blocks {
		if !a.End.After(a.Start) {
			t.Errorf("empty block %+v", a)
		}
		if !a.Pinned && a.Start.Before(in.Now.Add(-time.Minute)) && !isPrevious(in, a) {
			t.Errorf("block %+v starts before now", a)
		}
		if !a.Pinned && !isPrevious(in, a) && a.Start.Sub(a.Start.Truncate(grid)) != 0 {
			t.Errorf("block %+v is off the grid", a)
		}
		for _, b := range out.Blocks[i+1:] {
			if a.Start.Before(b.End.Add(brk)) && b.Start.Before(a.End.Add(brk)) {
				t.Errorf("blocks overlap with their break: %+v and %+v", a, b)
			}
		}
		for _, x := range in.Busy {
			if a.Start.Before(x.End) && x.Start.Before(a.End) && !a.Pinned {
				t.Errorf("block %+v is in busy time %+v", a, x)
			}
		}
	}
	byID := map[string]Task{}
	for _, tk := range in.Tasks {
		byID[tk.ID] = tk
	}
	end := map[string]time.Time{}
	for _, tp := range out.Tasks {
		if tp.PlannedMinutes != sum(blocks(out, tp.Task)) {
			t.Errorf("%s: planned %d, blocks sum %d", tp.Task, tp.PlannedMinutes, sum(blocks(out, tp.Task)))
		}
		end[tp.Task] = lastEnd(blocks(out, tp.Task))
	}
	for _, b := range out.Blocks {
		for _, dep := range byID[b.Task].BlockedBy {
			if e, ok := end[dep]; ok && !b.Pinned && b.Start.Before(e) {
				t.Errorf("%s starts at %v before its blocker %s ends at %v", b.Task, b.Start, dep, e)
			}
		}
		tk := byID[b.Task]
		if b.Pinned || isPrevious(in, b) || strings.EqualFold(tk.Hours, "any") {
			continue
		}
		var week Week
		if tk.Hours == "" || tk.Hours == "work" {
			week = in.Profile.WorkingHours
			if len(week) == 0 {
				week = Week(when.DefaultWorkingHours("").Days)
			}
		} else {
			for k, w := range in.Profile.Windows {
				if strings.EqualFold(k, tk.Hours) {
					week = w
				}
			}
		}
		iv, _ := when.WorkingHours{Zone: in.Profile.Zone, Days: week}.Within(when.Window{From: b.Start.Add(-24 * time.Hour), To: b.End.Add(24 * time.Hour)})
		if !contains(iv, when.Interval{Start: b.Start, End: b.End}) {
			t.Errorf("block %+v is outside its hours", b)
		}
	}
}

func isPrevious(in Input, b Block) bool {
	for _, p := range in.Previous {
		if p.Task == b.Task && p.Start.Equal(b.Start) && p.End.Equal(b.End) {
			return true
		}
	}
	return false
}

func TestPlaceSimple(t *testing.T) {
	out := planOf(t, Input{Now: monday, Profile: profile(), Tasks: []Task{
		{ID: "a", Title: "Write report", EstimateMinutes: 90},
	}})
	bs := blocks(out, "a")
	if len(bs) != 1 || !bs[0].Start.Equal(at(0, 9, 0)) || bs[0].Minutes() != 90 {
		t.Fatalf("blocks %+v", bs)
	}
	if tp := task(out, "a"); tp.Status != Scheduled || tp.PlannedMinutes != 90 {
		t.Fatalf("plan %+v", tp)
	}
}

func TestHardDeadlineBeatsPriority(t *testing.T) {
	// Six hours of urgent work and four of a hard deadline on Tuesday:
	// the hard one goes first, though its priority is low.
	out := planOf(t, Input{Now: monday, Profile: profile(), Tasks: []Task{
		{ID: "urgent", Title: "Urgent", EstimateMinutes: 360, Priority: "urgent", MinChunkMinutes: ip(0)},
		{ID: "hard", Title: "Filing", EstimateMinutes: 240, Priority: "low", Due: "2026-12-08", DeadlineKind: "hard"},
	}})
	if h := task(out, "hard"); h.Status != Scheduled || !hasReason(h, "hard deadline") {
		t.Fatalf("hard %+v", h)
	}
	if hb, ub := blocks(out, "hard"), blocks(out, "urgent"); !hb[0].Start.Before(ub[0].Start) {
		t.Fatalf("hard %+v after urgent %+v", hb, ub)
	}
}

func TestPriorityOrder(t *testing.T) {
	out := planOf(t, Input{Now: monday, Profile: profile(), Tasks: []Task{
		{ID: "low", Title: "Low", EstimateMinutes: 60, Priority: "low"},
		{ID: "high", Title: "High", EstimateMinutes: 60, Priority: "high"},
		{ID: "weighted", Title: "Weighted", EstimateMinutes: 60, Priority: "low", ProjectWeight: 5},
	}})
	if !blocks(out, "high")[0].Start.Before(blocks(out, "weighted")[0].Start) ||
		!blocks(out, "weighted")[0].Start.Before(blocks(out, "low")[0].Start) {
		t.Fatalf("order %+v", out.Blocks)
	}
}

func TestDependencyOrder(t *testing.T) {
	// The blocker has low priority, but its dependent's hard deadline
	// pulls it forward and it inherits the deadline.
	out := planOf(t, Input{Now: monday, Profile: profile(), Tasks: []Task{
		{ID: "other", Title: "Other", EstimateMinutes: 240, Priority: "urgent", MinChunkMinutes: ip(0)},
		{ID: "ship", Title: "Ship", EstimateMinutes: 120, Due: "2026-12-08", DeadlineKind: "hard", BlockedBy: []string{"design"}},
		{ID: "design", Title: "Design", EstimateMinutes: 120, Priority: "low"},
	}})
	ship, design := task(out, "ship"), task(out, "design")
	if !hasReason(ship, "after 'Design' (blocked)") {
		t.Fatalf("ship %+v", ship)
	}
	if !hasReason(design, "a task waiting for it is due") {
		t.Fatalf("design %+v", design)
	}
	if ship.Status != Scheduled || design.Status != Scheduled {
		t.Fatalf("statuses %+v %+v", ship, design)
	}
}

func TestBlockedByOthers(t *testing.T) {
	end := at(1, 12, 0)
	out := planOf(t, Input{Now: monday, Profile: profile(), Tasks: []Task{
		{ID: "a", Title: "A", EstimateMinutes: 60, BlockedBy: []string{"x"}},
		{ID: "b", Title: "B", EstimateMinutes: 60, BlockedBy: []string{"y"}},
		{ID: "c", Title: "C", EstimateMinutes: 60, BlockedBy: []string{"z"}},
	}, Others: map[string]Other{
		"x": {Title: "Bob's review", End: &end},
		"y": {Title: "Done thing", Done: true},
	}})
	if bs := blocks(out, "a"); len(bs) != 1 || bs[0].Start.Before(end) {
		t.Fatalf("a %+v", bs)
	}
	if bs := blocks(out, "b"); len(bs) != 1 || !bs[0].Start.Equal(at(0, 9, 0)) {
		t.Fatalf("b %+v", bs)
	}
	if c := task(out, "c"); c.Status != Unplanned || !hasReason(c, "a task you cannot see") {
		t.Fatalf("c %+v", c)
	}
}

func TestCycle(t *testing.T) {
	out := planOf(t, Input{Now: monday, Profile: profile(), Tasks: []Task{
		{ID: "a", Title: "A", EstimateMinutes: 60, BlockedBy: []string{"b"}},
		{ID: "b", Title: "B", EstimateMinutes: 60, BlockedBy: []string{"a"}},
	}})
	if task(out, "a").Status != Unplanned || task(out, "b").Status != Unplanned || len(out.Blocks) != 0 {
		t.Fatalf("plan %+v", out)
	}
}

func TestFocusWindows(t *testing.T) {
	p := profile()
	p.FocusWindows = Week{"mon": {{Start: "13:00", End: "16:00"}}}
	out := planOf(t, Input{Now: monday, Profile: p, Tasks: []Task{
		{ID: "deep", Title: "Deep work", EstimateMinutes: 120, MinChunkMinutes: ip(0)},
		{ID: "small", Title: "Small", EstimateMinutes: 30},
	}})
	if bs := blocks(out, "deep"); len(bs) != 1 || !bs[0].Start.Equal(at(0, 13, 0)) {
		t.Fatalf("deep %+v", bs)
	}
	if !hasReason(task(out, "deep"), "focus hours") {
		t.Fatalf("deep %+v", task(out, "deep"))
	}
	if bs := blocks(out, "small"); !bs[0].Start.Equal(at(0, 9, 0)) {
		t.Fatalf("small %+v", bs)
	}
}

func TestMeetingCap(t *testing.T) {
	p := profile()
	p.MaxMeetingMinutesPerDay = 120
	out := planOf(t, Input{Now: monday, Profile: p, Busy: []Busy{
		{Start: at(0, 9, 0), End: at(0, 10, 30), Meeting: true},
		{Start: at(0, 14, 0), End: at(0, 15, 0), Meeting: true},
	}, Tasks: []Task{{ID: "a", Title: "A", EstimateMinutes: 60}}})
	if bs := blocks(out, "a"); len(bs) != 1 || !bs[0].Start.Equal(at(1, 9, 0)) {
		t.Fatalf("a %+v", bs)
	}
}

func TestBusyAndBreaks(t *testing.T) {
	out := planOf(t, Input{Now: monday, Profile: profile(), Busy: []Busy{
		{Start: at(0, 9, 30), End: at(0, 10, 0), Meeting: true},
	}, Tasks: []Task{
		{ID: "a", Title: "A", EstimateMinutes: 60, MinChunkMinutes: ip(0)},
		{ID: "b", Title: "B", EstimateMinutes: 20, Priority: "none"},
	}})
	// A break after the meeting, and a break between blocks.
	if bs := blocks(out, "a"); !bs[0].Start.Equal(at(0, 10, 10)) {
		t.Fatalf("a %+v", bs)
	}
	// b fits before the meeting with its break (9:00 to 9:20).
	if bs := blocks(out, "b"); !bs[0].Start.Equal(at(0, 9, 0)) {
		t.Fatalf("b %+v", bs)
	}
}

func TestChunks(t *testing.T) {
	// Two free hours a day: a 5-hour task splits into chunks of at least 60.
	p := profile()
	p.WorkingHours = Week{"mon": {{Start: "09:00", End: "11:00"}}, "tue": {{Start: "09:00", End: "11:00"}}, "wed": {{Start: "09:00", End: "11:00"}}}
	out := planOf(t, Input{Now: monday, Profile: p, Tasks: []Task{
		{ID: "a", Title: "A", EstimateMinutes: 300, MinChunkMinutes: ip(60)},
	}})
	bs := blocks(out, "a")
	if len(bs) != 3 || sum(bs) != 300 {
		t.Fatalf("blocks %+v", bs)
	}
	for i, b := range bs {
		if b.Minutes() < 60 || b.Chunk != i+1 {
			t.Fatalf("block %+v", b)
		}
	}
	if !hasReason(task(out, "a"), "in 3 blocks") {
		t.Fatalf("plan %+v", task(out, "a"))
	}
}

func TestLateAndAtRisk(t *testing.T) {
	p := profile()
	p.WorkingHours = Week{"mon": {{Start: "09:00", End: "11:00"}}}
	out := planOf(t, Input{Now: monday, Profile: p, Tasks: []Task{
		{ID: "late", Title: "Late", EstimateMinutes: 180, Due: "2026-12-07", DeadlineKind: "hard", Priority: "urgent"},
		{ID: "risk", Title: "Risk", EstimateMinutes: 600, Priority: "low"},
		{ID: "none", Title: "No estimate"},
	}})
	if l := task(out, "late"); l.Status != Late || !hasReason(l, "not enough free time") {
		t.Fatalf("late %+v", l)
	}
	if r := task(out, "risk"); r.Status != Unplanned || !hasReason(r, "no free time") {
		t.Fatalf("risk %+v", r)
	}
	if n := task(out, "none"); n.Status != Unplanned || !hasReason(n, "no estimate") {
		t.Fatalf("none %+v", n)
	}
}

func TestPartlyPlaced(t *testing.T) {
	p := profile()
	p.WorkingHours = Week{"mon": {{Start: "09:00", End: "11:00"}}}
	out := planOf(t, Input{Now: monday, Profile: p, Tasks: []Task{{ID: "a", Title: "A", EstimateMinutes: 600}}})
	if a := task(out, "a"); a.Status != AtRisk || a.PlannedMinutes != 120 || !hasReason(a, "only 120 of 600") {
		t.Fatalf("a %+v", a)
	}
}

func TestStartDateAndWindows(t *testing.T) {
	p := profile()
	p.Windows = map[string]Week{"Evenings": {"tue": {{Start: "19:00", End: "21:00"}}}}
	out := planOf(t, Input{Now: monday, Profile: p, Tasks: []Task{
		{ID: "later", Title: "Later", EstimateMinutes: 60, Start: "2026-12-09"},
		{ID: "eve", Title: "Evening", EstimateMinutes: 60, Hours: "evenings"},
		{ID: "bad", Title: "Bad", EstimateMinutes: 60, Hours: "nowhere"},
		{ID: "any", Title: "Any", EstimateMinutes: 60, Hours: "any", Priority: "low"},
	}})
	if bs := blocks(out, "later"); !bs[0].Start.Equal(at(2, 9, 0)) || !hasReason(task(out, "later"), "not before Wed Dec 9") {
		t.Fatalf("later %+v %+v", bs, task(out, "later"))
	}
	if bs := blocks(out, "eve"); !bs[0].Start.Equal(at(1, 19, 0)) {
		t.Fatalf("eve %+v", bs)
	}
	if task(out, "bad").Status != Unplanned {
		t.Fatalf("bad %+v", task(out, "bad"))
	}
	if bs := blocks(out, "any"); !bs[0].Start.Equal(at(0, 8, 0)) {
		t.Fatalf("any %+v", bs)
	}
}

func TestPinnedAndSpent(t *testing.T) {
	pin := Block{Task: "a", Start: at(0, 15, 0), End: at(0, 16, 0)}
	out := planOf(t, Input{Now: monday, Profile: profile(), Pinned: []Block{pin}, Tasks: []Task{
		{ID: "a", Title: "A", EstimateMinutes: 150, SpentMinutes: 30},
	}})
	bs := blocks(out, "a")
	if sum(bs) != 120 || !bs[len(bs)-1].Pinned || !bs[len(bs)-1].Start.Equal(pin.Start) {
		t.Fatalf("blocks %+v", bs)
	}
	if !hasReason(task(out, "a"), "a block you placed stays put") {
		t.Fatalf("a %+v", task(out, "a"))
	}
}

func TestStability(t *testing.T) {
	in := Input{Now: monday, Profile: profile(), Tasks: []Task{
		{ID: "a", Title: "A", EstimateMinutes: 60},
		{ID: "b", Title: "B", EstimateMinutes: 90},
		{ID: "c", Title: "C", EstimateMinutes: 45, Due: "2026-12-11"},
	}}
	first := planOf(t, in)
	// A new low-priority task and an hour later: the earlier blocks stay.
	in.Now = monday.Add(time.Hour)
	in.Previous = first.Blocks
	in.Tasks = append(in.Tasks, Task{ID: "d", Title: "D", EstimateMinutes: 60, Priority: "none"})
	second := planOf(t, in)
	for _, b := range first.Blocks {
		if !containsBlock(second.Blocks, b) {
			t.Errorf("block %+v moved: %+v", b, second.Blocks)
		}
	}
	// A new urgent task: blocks inside the freeze stay, later ones may move.
	in.Tasks = append(in.Tasks, Task{ID: "e", Title: "E", EstimateMinutes: 60, Priority: "urgent"})
	in.Now = at(0, 8, 50)
	third := planOf(t, in)
	for _, b := range first.Blocks {
		if b.Start.Before(in.Now.Add(DefaultFreeze*time.Minute)) && !containsBlock(third.Blocks, b) {
			t.Errorf("frozen block %+v moved", b)
		}
	}
}

func containsBlock(in []Block, b Block) bool {
	for _, x := range in {
		if x.Task == b.Task && x.Start.Equal(b.Start) && x.End.Equal(b.End) {
			return true
		}
	}
	return false
}

func TestDeterministic(t *testing.T) {
	in := randomInput(rand.New(rand.NewSource(7)), 60)
	a := planOf(t, in)
	for i := 0; i < 5; i++ {
		shuffled := in
		shuffled.Tasks = append([]Task(nil), in.Tasks...)
		rand.New(rand.NewSource(int64(i))).Shuffle(len(shuffled.Tasks), func(x, y int) {
			shuffled.Tasks[x], shuffled.Tasks[y] = shuffled.Tasks[y], shuffled.Tasks[x]
		})
		if b := planOf(t, shuffled); !reflect.DeepEqual(a, b) {
			t.Fatal("plans differ for the same tasks in another order")
		}
	}
}

func TestProperties(t *testing.T) {
	for seed := int64(1); seed <= 40; seed++ {
		in := randomInput(rand.New(rand.NewSource(seed)), 25)
		t.Run(fmt.Sprint(seed), func(t *testing.T) { planOf(t, in) })
	}
}

func randomInput(r *rand.Rand, n int) Input {
	p := Profile{Zone: "America/Chicago", PlanDays: 14, MaxMeetingMinutesPerDay: 240,
		FocusWindows: Week{"tue": {{Start: "09:00", End: "12:00"}}, "thu": {{Start: "13:00", End: "16:00"}}},
		Windows:      map[string]Week{"evenings": {"mon": {{Start: "18:00", End: "21:00"}}, "wed": {{Start: "18:00", End: "21:00"}}}}}
	in := Input{Now: monday.Add(time.Duration(r.Intn(600)) * time.Minute), Profile: p}
	for d := 0; d < 14; d++ {
		for k := 0; k < r.Intn(4); k++ {
			s := at(d, 9+r.Intn(8), 15*r.Intn(4))
			in.Busy = append(in.Busy, Busy{Start: s, End: s.Add(time.Duration(15+15*r.Intn(6)) * time.Minute), Meeting: r.Intn(4) > 0})
		}
	}
	prios := []string{"", "low", "medium", "high", "urgent"}
	hours := []string{"", "", "", "work", "evenings", "any"}
	for i := 0; i < n; i++ {
		tk := Task{ID: fmt.Sprintf("t%03d", i), Title: fmt.Sprintf("Task %d", i),
			EstimateMinutes: 15 * r.Intn(17), Priority: prios[r.Intn(len(prios))],
			ProjectWeight: r.Intn(6), Hours: hours[r.Intn(len(hours))], Rank: fmt.Sprintf("r%03d", r.Intn(1000))}
		if r.Intn(3) == 0 {
			tk.Due = monday.AddDate(0, 0, r.Intn(14)).Format("2006-01-02")
			if r.Intn(2) == 0 {
				tk.DeadlineKind = "hard"
			}
		}
		if r.Intn(4) == 0 {
			tk.MinChunkMinutes = ip(15 * r.Intn(5))
		}
		if i > 0 && r.Intn(4) == 0 {
			tk.BlockedBy = []string{fmt.Sprintf("t%03d", r.Intn(i))}
		}
		in.Tasks = append(in.Tasks, tk)
	}
	return in
}

func BenchmarkPlan(b *testing.B) {
	in := randomInput(rand.New(rand.NewSource(1)), 200)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := Plan(in); err != nil {
			b.Fatal(err)
		}
	}
}

func TestStabilityNewMeeting(t *testing.T) {
	for seed := int64(1); seed <= 40; seed++ {
		r := rand.New(rand.NewSource(seed))
		in := randomInput(r, 20)
		strict := seed%2 == 0 // without due dates nothing else may move
		if strict {
			for i := range in.Tasks {
				in.Tasks[i].Due = ""
			}
		}
		first := planOf(t, in)
		if len(first.Blocks) == 0 {
			continue
		}
		hit := first.Blocks[r.Intn(len(first.Blocks))]
		if hit.Start.Before(in.Now.Add(DefaultFreeze * time.Minute)) {
			continue
		}
		in.Previous = first.Blocks
		in.Busy = append(append([]Busy(nil), in.Busy...), Busy{Start: hit.Start, End: hit.Start.Add(30 * time.Minute), Meeting: true})
		second := planOf(t, in)
		moved := map[string]bool{}
		for _, b := range first.Blocks {
			if !containsBlock(second.Blocks, b) {
				moved[b.Task] = true
			}
		}
		// Only the task it hit and tasks that follow it may move, unless a
		// deadline pushes the hit task into others' time (stability gives
		// way to deadlines).
		follows := map[string]bool{hit.Task: true}
		meeting := Block{Start: hit.Start.Add(-DefaultBreak * time.Minute), End: hit.Start.Add((30 + DefaultBreak) * time.Minute)}
		for _, b := range first.Blocks {
			if overlapsAny(b, []Block{meeting}) {
				follows[b.Task] = true
			}
		}
		for changed := true; changed; {
			changed = false
			for _, tk := range in.Tasks {
				for _, b := range tk.BlockedBy {
					if follows[b] && !follows[tk.ID] {
						follows[tk.ID], changed = true, true
					}
				}
			}
		}
		due := map[string]bool{}
		for _, tk := range in.Tasks {
			due[tk.ID] = tk.Due != ""
		}
		for _, tk := range in.Tasks { // and the blockers of tasks with a due
			if tk.Due != "" {
				for _, b := range tk.BlockedBy {
					due[b] = true
				}
			}
		}
		for id := range moved {
			if !follows[id] && (strict || !due[hit.Task] && !due[id]) {
				t.Errorf("seed %d: a meeting over %s moved %s", seed, hit.Task, id)
			}
		}
	}
}

// A block inside the freeze stays, unless a meeting now covers it.
func TestFreezeGivesWayToMeetings(t *testing.T) {
	in := Input{Now: monday.Add(55 * time.Minute), Profile: profile(), Tasks: []Task{{ID: "a", Title: "A", EstimateMinutes: 60}},
		Previous: []Block{{Task: "a", Start: at(0, 9, 0), End: at(0, 10, 0)}}}
	if bs := blocks(planOf(t, in), "a"); len(bs) != 1 || !bs[0].Start.Equal(at(0, 9, 0)) {
		t.Fatalf("frozen block moved: %+v", bs)
	}
	in.Busy = []Busy{{Start: at(0, 9, 0), End: at(0, 9, 30), Meeting: true}}
	if bs := blocks(planOf(t, in), "a"); len(bs) != 1 || !bs[0].Start.Equal(at(0, 9, 40)) {
		t.Fatalf("block under a meeting: %+v", bs)
	}
}
