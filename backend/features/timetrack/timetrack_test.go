package timetrack_test

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/timetrack"
)

func sid(u uint64) string { return fmt.Sprint(u) }

// The document holds the app's parts; seeding (in setup) imports it,
// which checks it whole.
func TestDocument(t *testing.T) {
	d, err := timetrack.Document()
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Parts.Entities) != 3 || len(d.Parts.Graphs) != 7 {
		t.Fatalf("%d entity types and %d graphs", len(d.Parts.Entities), len(d.Parts.Graphs))
	}
}

// running gives someone's entries with no end, as they read them.
func (f *fixture) running(who uint64) []map[string]any {
	var out []map[string]any
	for _, r := range f.find(user(who), timetrack.EntityEntry, map[string]any{"user": sid(who)}) {
		if fmt.Sprint(r["end"]) == "" || r["end"] == nil {
			out = append(out, r)
		}
	}
	return out
}

// Forge 47c-1: a person's timer runs one entry; starting another stops
// it, starting the same subject again does nothing, stopping ends it with
// its minutes; nobody runs another's timer or reads another's time.
func TestTimer(t *testing.T) {
	f := setup(t)
	f.okOn(ana, "timetrack.start", timetrack.EntityTimer, sid(ana), map[string]any{"title": "Launch plan", "entity": "taskItem", "id": "t1", "project": "p1"})
	run := f.running(ana)
	if len(run) != 1 || run[0]["title"] != "Launch plan" || run[0]["subjectId"] != "t1" || run[0]["source"] != "timer" || run[0]["state"] != "open" || run[0]["week"] == "" {
		t.Fatalf("Ana's running entries: %v", run)
	}
	first := fmt.Sprint(run[0]["_id"])
	if tm := f.get(timetrack.EntityTimer, sid(ana)); fmt.Sprint(tm["entry"]) != first {
		t.Fatalf("Ana's timer: %v", tm)
	}
	// the same subject again does nothing
	f.okOn(ana, "timetrack.start", timetrack.EntityTimer, sid(ana), map[string]any{"title": "Launch plan", "entity": "taskItem", "id": "t1"})
	if all := f.find(user(ana), timetrack.EntityEntry, map[string]any{"user": sid(ana)}); len(all) != 1 {
		t.Fatalf("a second start on the same task made an entry: %v", all)
	}
	// another subject stops the first
	f.okOn(ana, "timetrack.start", timetrack.EntityTimer, sid(ana), map[string]any{"title": "Email"})
	run = f.running(ana)
	if len(run) != 1 || run[0]["title"] != "Email" {
		t.Fatalf("after starting Email: %v", run)
	}
	if e := f.get(timetrack.EntityEntry, first); fmt.Sprint(e["end"]) == "" || e["minutes"] == nil {
		t.Fatalf("the first entry was not ended: %v", e)
	}
	// stop ends it, with a note
	f.okOn(ana, "timetrack.stop", timetrack.EntityTimer, sid(ana), map[string]any{"note": "inbox zero"})
	if run = f.running(ana); len(run) != 0 {
		t.Fatalf("still running after stop: %v", run)
	}
	if tm := f.get(timetrack.EntityTimer, sid(ana)); fmt.Sprint(tm["entry"]) != "" {
		t.Fatalf("the timer still names an entry: %v", tm)
	}
	f.refused(user(ana), "timetrack.stop", sid(ana), map[string]any{}, "no_timer")
	f.refused(user(ana), "timetrack.start", sid(ana), map[string]any{"title": " "}, "title")
	f.refused(user(ana), "timetrack.start", sid(ana), map[string]any{"title": "x", "entity": "taskItem"}, "both entity and id")
	// nobody runs another's timer, or reads another's time
	f.refused(user(bo), "timetrack.start", sid(ana), map[string]any{"title": "Sneaky"}, "own timer")
	if got := f.find(user(bo), timetrack.EntityEntry, map[string]any{"user": sid(ana)}); len(got) != 0 {
		t.Fatalf("Bo reads Ana's time: %v", got)
	}
	// a Time manager does
	f.grantApp(bo, "manager")
	if got := f.find(user(bo), timetrack.EntityEntry, map[string]any{"user": sid(ana)}); len(got) != 2 {
		t.Fatalf("the manager reads %d of Ana's entries", len(got))
	}
}

// Two devices starting timers at once leave one running entry: the second
// start is decided again against the first's timer and stops its entry.
func TestTwoDevicesStartOneTimer(t *testing.T) {
	f := setup(t)
	var wg sync.WaitGroup
	for i := range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res := f.doAs(user(ana), "timetrack.start", sid(ana), map[string]any{"title": fmt.Sprintf("Device %d", i)})
			if res.Common.Code >= 300 {
				t.Errorf("start %d: %s %+v", i, res.Common.Message, res.Problems)
			}
		}()
	}
	wg.Wait()
	f.settle()
	if run := f.running(ana); len(run) != 1 {
		t.Fatalf("%d entries run after four starts at once: %v", len(run), run)
	}
	if all := f.find(user(ana), timetrack.EntityEntry, map[string]any{"user": sid(ana)}); len(all) != 4 {
		t.Fatalf("%d entries after four starts", len(all))
	}
}

// Logged time: from start and minutes or end, in the week of its start;
// checked; a person changes only their own open entries.
func TestLog(t *testing.T) {
	f := setup(t)
	f.okOn(ana, "timetrack.log", timetrack.EntityEntry, "e1", map[string]any{"title": "Review", "start": "2026-12-09T09:00:00-06:00", "minutes": 90, "billable": true})
	e := f.get(timetrack.EntityEntry, "e1")
	if e["start"] != "2026-12-09T15:00:00Z" || e["end"] != "2026-12-09T16:30:00Z" || fmt.Sprint(e["minutes"]) != "90" || e["week"] != "2026-12-07" || e["source"] != "manual" || e["billable"] != true {
		t.Fatalf("the logged entry: %v", e)
	}
	f.okOn(ana, "timetrack.log", timetrack.EntityEntry, "e2", map[string]any{"title": "Planned block", "start": "2026-12-13T23:00:00Z", "end": "2026-12-14T00:30:00Z", "source": "block", "block": "ev1"})
	if e := f.get(timetrack.EntityEntry, "e2"); fmt.Sprint(e["minutes"]) != "90" || e["week"] != "2026-12-07" || e["block"] != "ev1" {
		t.Fatalf("the block's entry: %v", e)
	}
	for _, c := range []struct {
		args map[string]any
		want string
	}{
		{map[string]any{"title": "x", "start": "tomorrow", "minutes": 5}, "RFC 3339"},
		{map[string]any{"title": "x", "start": "2026-12-09T09:00:00Z"}, "end or minutes"},
		{map[string]any{"title": "x", "start": "2026-12-09T09:00:00Z", "minutes": 0}, "1 to 1440"},
		{map[string]any{"title": "x", "start": "2026-12-09T09:00:00Z", "end": "2026-12-09T08:00:00Z"}, "ends after it starts"},
		{map[string]any{"title": "x", "start": "2026-12-09T09:00:00Z", "end": "2026-12-11T08:00:00Z"}, "at most 24 hours"},
		{map[string]any{"title": "x", "start": "2026-12-09T09:00:00Z", "minutes": 5, "source": "block"}, "block's event id"},
	} {
		f.refused(user(ana), "timetrack.log", "e9", c.args, c.want)
	}
	f.refused(user(ana), "timetrack.log", "e1", map[string]any{"title": "again", "start": "2026-12-09T09:00:00Z", "minutes": 5}, "already")
	// Bo cannot change Ana's entry; Ana cannot change a submitted one
	f.refused(user(bo), "record.update", "e1", map[string]any{"entity": timetrack.EntityEntry, "set": map[string]any{"minutes": 600}}, "")
	f.okOn(ana, "record.update", timetrack.EntityEntry, "e1", map[string]any{"entity": timetrack.EntityEntry, "set": map[string]any{"note": "fixed"}})
	svc := features.ServiceArgs{Ctx: user(ana).Ctx, Principal: features.ServicePrincipal(features.LocalTenantID)}
	if res := f.doAs(svc, "record.update", "e1", map[string]any{"entity": timetrack.EntityEntry, "set": map[string]any{"state": "submitted"}}); res.Common.Code >= 300 {
		t.Fatalf("submit: %s", res.Common.Message)
	}
	f.settle()
	f.refused(user(ana), "record.update", "e1", map[string]any{"entity": timetrack.EntityEntry, "set": map[string]any{"minutes": 5}}, "row_rule")
}

// The tools: start, stop, log and a summary of the caller's own time.
func TestTools(t *testing.T) {
	f := setup(t)
	if r := f.tool(user(ana), "timetrack.startTimer", map[string]any{"title": "Launch plan", "entity": "taskItem", "id": "t1"}); r["started"] != true {
		t.Fatalf("start: %v", r)
	}
	f.settle()
	today := time.Now().UTC()
	r := f.tool(user(ana), "timetrack.logTime", map[string]any{"title": "Launch plan", "entity": "taskItem", "id": "t1", "start": today.Add(-3 * time.Hour).Format(time.RFC3339), "minutes": 60})
	if r["entry"] == nil || r["error"] != nil {
		t.Fatalf("log: %v", r)
	}
	f.tool(user(ana), "timetrack.logTime", map[string]any{"title": "Hiring", "start": today.Add(-5 * time.Hour).Format(time.RFC3339), "minutes": 30})
	f.settle()
	s, _ := f.tool(user(ana), "timetrack.summary", map[string]any{"from": today.AddDate(0, 0, -1).Format("2006-01-02")})["summary"].(map[string]any)
	groups, _ := s["groups"].([]any)
	if fmt.Sprint(s["totalMinutes"]) != "90" || len(groups) != 2 || s["running"] == nil {
		t.Fatalf("the summary: %v", s)
	}
	if g := groups[0].(map[string]any); g["title"] != "Launch plan" || fmt.Sprint(g["minutes"]) != "60" {
		t.Fatalf("the first group: %v", g)
	}
	if r := f.tool(user(ana), "timetrack.stopTimer", map[string]any{}); r["stopped"] != true {
		t.Fatalf("stop: %v", r)
	}
	f.settle()
	if r := f.tool(user(ana), "timetrack.stopTimer", map[string]any{}); r["error"] == nil {
		t.Fatalf("a second stop: %v", r)
	}
	// Bo's summary has none of Ana's time
	if s := f.tool(user(bo), "timetrack.summary", map[string]any{"from": "2020-01-01"})["summary"].(map[string]any); fmt.Sprint(s["totalMinutes"]) != "0" {
		t.Fatalf("Bo's summary: %v", s)
	}
}
