package steps

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/logs/services/logsservice"
	"github.com/SgtFlame/foundation/backend/features/metrics"
)

var began = time.Date(2026, 12, 23, 5, 0, 0, 0, time.UTC)

func at(ms int) time.Time    { return began.Add(time.Duration(ms) * time.Millisecond) }
func ms(n int) time.Duration { return time.Duration(n) * time.Millisecond }
func one(id, up, kind, name string, from, took int) metrics.Timed {
	return metrics.Timed{ID: id, Parent: up, Kind: kind, Name: name, Outcome: "ok", Start: at(from), Took: ms(took), Count: 1, Last: at(from + took)}
}

// stored are parts as VictoriaLogs gives them back: every value is text.
func stored(t *testing.T, instance string, parts ...metrics.Part) []logsservice.Row {
	var out []logsservice.Row
	for _, p := range parts {
		for _, line := range Lines(p, "foundation", instance) {
			var m map[string]any
			d := json.NewDecoder(strings.NewReader(string(line)))
			d.UseNumber()
			if err := d.Decode(&m); err != nil {
				t.Fatal(err)
			}
			r := logsservice.Row{}
			for k, v := range m {
				r[k] = fmt.Sprint(v)
			}
			out = append([]logsservice.Row{r}, out...) // newest first, as they come
		}
	}
	return out
}

func find(t *testing.T, tr Trace, id string) Row {
	t.Helper()
	for _, r := range tr.Rows {
		if r.ID == id {
			return r
		}
	}
	t.Fatalf("no row %s", id)
	return Row{}
}

func TestTreeOfARequest(t *testing.T) {
	reads := one("reads", "decide", "database", "query records", 20, 300)
	reads.Count, reads.Last = 42, at(500)
	command := metrics.Part{Trace: "trace-one", Tenant: "4", Steps: []metrics.Timed{
		one("wait", "cmd", "wait", "others on the same thing", 0, 10),
		reads,
		one("svc", "decide", "service.call", "kb.Read", 600, 2000),
		one("decide", "cmd", "decide", "decision", 10, 2690),
		one("commit", "cmd", "commit", "rec", 2700, 50),
		one("cmd", "", "command", "tasks.create", 0, 2760),
	}}
	service := metrics.Part{Trace: "trace-one", Steps: []metrics.Timed{
		one("sql", "part", "database", "query files", 700, 1800),
		one("part", "svc", "service", "kb.Read", 610, 1980),
	}}
	later := metrics.Part{Trace: "trace-one", Steps: []metrics.Timed{one("job", "commit", "job", "send", 3000, 5000)}, Left: 3}
	rows := append(stored(t, "one", command), stored(t, "two", service)...)
	rows = append(rows, stored(t, "one", later)...)
	rows = append(rows, logsservice.Row{"_time": at(800).Format(time.RFC3339Nano), "_msg": "slow query", "level": "warn", "instance": "two", "trace": "trace-one"})

	tr := TreeOf("trace-one", rows)
	if tr.Away != "" || tr.Took != 2760 || tr.All != 8000 || tr.Name != "command tasks.create" || tr.Count != 50 || tr.Left != 3 || tr.At != began.UnixMilli() {
		t.Fatalf("the request is %+v", tr)
	}
	var order []string
	for _, r := range tr.Rows {
		order = append(order, fmt.Sprintf("%d %s", r.Depth, r.ID))
	}
	want := "0 cmd|1 wait|1 decide|2 reads|2 svc|3 part|4 sql|5 log-0|1 commit|2 job"
	if got := strings.Join(order, "|"); got != want {
		t.Errorf("in the order\n%s, want\n%s", got, want)
	}
	for id, main := range map[string]bool{"cmd": true, "decide": true, "svc": true, "part": true, "sql": true, "commit": true, "job": false} {
		if r := find(t, tr, id); r.Main != main {
			t.Errorf("%s main is %v", id, r.Main)
		}
	}
	if r := find(t, tr, "job"); !r.Later {
		t.Error("nobody waited for the job")
	}
	if find(t, tr, "part").Later || tr.Most != "sql" {
		t.Errorf("most of it went to %s", tr.Most)
	}
	if r := find(t, tr, "decide"); r.Own != 390 { // 2690 less the reads' 300 and the call's 2000
		t.Errorf("the decision itself took %v", r.Own)
	}
	if r := find(t, tr, "reads"); r.Count != 42 || r.Took != 300 || r.Span != 480 || r.Offset != 20 {
		t.Errorf("the reads are %+v", r)
	}
}

// What ran beside the step that was waited for is not where the time went,
// however long it took
func TestMostIsWaitedFor(t *testing.T) {
	beside := one("beside", "page", "query", "entity.describe", 10, 40)
	beside.Count, beside.Took = 3, 90*time.Millisecond
	tr := TreeOf("t", stored(t, "i", metrics.Part{Trace: "t", Steps: []metrics.Timed{
		beside,
		one("find", "page", "query", "records.find", 10, 60),
		one("page", "", "page", "main", 0, 72),
	}}))
	if tr.Most != "find" || find(t, tr, "beside").Main || find(t, tr, "beside").Own != 40 {
		t.Errorf("most of it went to %s: %+v", tr.Most, tr.Rows)
	}
}

func TestTreeWithoutSteps(t *testing.T) {
	if tr := TreeOf("t", []logsservice.Row{{"_time": at(0).Format(time.RFC3339Nano), "_msg": "x"}}); tr.Away == "" || tr.Rows == nil {
		t.Errorf("%+v", tr)
	}
	// Steps whose cause was not kept, or name each other, are still told
	a, b := one("a", "b", "node", "x", 0, 5), one("b", "a", "node", "y", 0, 6)
	if tr := TreeOf("t", stored(t, "i", metrics.Part{Trace: "t", Steps: []metrics.Timed{a, b}})); len(tr.Rows) != 2 {
		t.Errorf("a circle gives %+v", tr)
	}
	if tr := TreeOf("t", stored(t, "i", metrics.Part{Trace: "t", Steps: []metrics.Timed{one("a", "gone", "job", "x", 0, 5)}})); len(tr.Rows) != 1 || !tr.Rows[0].Main {
		t.Errorf("an orphan gives %+v", tr)
	}
}
