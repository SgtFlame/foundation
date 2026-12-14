package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/cognition"
	"github.com/SgtFlame/foundation/backend/features/cognition/traces"
	"github.com/SgtFlame/foundation/backend/features/db"
	"github.com/SgtFlame/foundation/backend/features/extensions"
)

// naps counts the naps a cancellation cut short.
type naps struct{ cut atomic.Int32 }

// parallelEngine is newEngine with a test.nap node (sleeps ms, notes
// whether it ran sandboxed, fails for the name "fail") and the graph nap
// calling it.
func parallelEngine(t *testing.T) (*Engine, *naps) {
	t.Helper()
	gdb, err := db.Open(db.WithPath(filepath.Join(t.TempDir(), "test.db")))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(gdb, cognition.Models()...); err != nil {
		t.Fatal(err)
	}
	reg := extensions.NewRegistry()
	(&toy{}).contribute(reg)
	n := &naps{}
	described(reg, cognition.NodeType{
		Descriptor: extensions.Descriptor{ID: "test.nap"}, Title: "Nap",
		Pins: cognition.Pins{
			In:  []cognition.Pin{cognition.ExecPin(cognition.Then, ""), cognition.DataPin("ms", "Ms", "number", ""), cognition.DataPin("name", "Name", "string", "")},
			Out: []cognition.Pin{cognition.ExecPin(cognition.Then, ""), cognition.DataPin("out", "Out", "string", "")},
		},
		Run: func(x *cognition.Exec, in cognition.Values) (cognition.Values, string, error) {
			ms, _ := cognition.Get[int](in, "ms")
			name, _ := cognition.Get[string](in, "name")
			if name == "fail" {
				return nil, "", errors.New("refused")
			}
			select {
			case <-time.After(time.Duration(ms) * time.Millisecond):
			case <-x.Context().Done():
				n.cut.Add(1)
				return nil, "", x.Context().Err()
			}
			if _, ok := SandboxOf(x.Context()); ok {
				name += "+sandbox"
			}
			return cognition.Values{"out": name}, cognition.Then, nil
		},
	})
	nap := cognition.Graph{Kind: cognition.KindFunction,
		Nodes: []cognition.Node{
			{ID: "on", Type: "event.call", Config: json.RawMessage(`{"outputs": [{"id": "ms", "type": "number", "description": "how long"}, {"id": "name", "type": "string", "description": "who"}]}`)},
			{ID: "nap", Type: "test.nap"}, {ID: "ret", Type: "flow.return", Config: returns("string")},
		},
		Edges: []cognition.Edge{edge("on", "then", "nap", "then"), edge("on", "ms", "nap", "ms"), edge("on", "name", "nap", "name"),
			edge("nap", "then", "ret", "then"), edge("nap", "out", "ret", "out")},
	}
	item := cognition.Graph{Kind: cognition.KindFunction,
		Nodes: []cognition.Node{
			{ID: "on", Type: "event.call", Config: json.RawMessage(`{"outputs": [{"id": "item", "type": "string", "description": "the item"}, {"id": "ms", "type": "number", "description": "how long"}]}`)},
			{ID: "nap", Type: "test.nap"}, {ID: "ret", Type: "flow.return", Config: returns("string")},
		},
		Edges: []cognition.Edge{edge("on", "then", "nap", "then"), edge("on", "ms", "nap", "ms"), edge("on", "item", "nap", "name"),
			edge("nap", "then", "ret", "then"), edge("nap", "out", "ret", "out")},
	}
	cognition.Graphs.Register(reg, cognition.BuiltIn{Descriptor: extensions.Descriptor{ID: "nap"}, Graph: nap})
	cognition.Graphs.Register(reg, cognition.BuiltIn{Descriptor: extensions.Descriptor{ID: "item"}, Graph: item})
	e := New(traces.In(gdb), reg, nil)
	t.Cleanup(e.purges.Wait)
	return e, n
}

// forkJoin is a graph starting nap for each of ms (named n0, n1, …) and
// awaiting them with the await config, returning Await's values.
func forkJoin(t *testing.T, e *Engine, ms []int, await string) cognition.Graph {
	t.Helper()
	g, _ := e.Graph(args(), "nap")
	in, out := cognition.SignatureOf(g, e.NodeTypes())
	cfg, _ := json.Marshal(map[string]any{"graph": "nap", "inputs": in, "outputs": out})
	nodes := []cognition.Node{{ID: "start", Type: "test.start"},
		{ID: "await", Type: "flow.await", Config: json.RawMessage(await)},
		{ID: "ret", Type: "flow.return", Config: json.RawMessage(`{"outputs": [{"id": "outputs", "type": "json"}, {"id": "results", "type": "json"}, {"id": "first", "type": "number"}, {"id": "exit", "type": "string"}]}`)},
		{ID: "ret2", Type: "flow.return", Config: json.RawMessage(`{"outputs": [{"id": "results", "type": "json"}, {"id": "exit", "type": "string"}]}`)},
		{ID: "then", Type: "data.expression", Config: json.RawMessage(`{"expr":"\"then\"","type":"string"}`)},
		{ID: "timedOut", Type: "data.expression", Config: json.RawMessage(`{"expr":"\"timedOut\"","type":"string"}`)},
	}
	edges := []cognition.Edge{edge("await", "then", "ret", "then"), edge("await", "outputs", "ret", "outputs"), edge("await", "results", "ret", "results"),
		edge("await", "first", "ret", "first"), edge("then", "value", "ret", "exit"),
		edge("await", "timedOut", "ret2", "then"), edge("await", "results", "ret2", "results"), edge("timedOut", "value", "ret2", "exit")}
	prev := "start"
	for i, d := range ms {
		id := fmt.Sprintf("s%d", i)
		nodes = append(nodes, cognition.Node{ID: id, Type: "flow.start", Config: cfg},
			cognition.Node{ID: id + "ms", Type: "data.expression", Config: json.RawMessage(fmt.Sprintf(`{"expr":"%d","type":"number"}`, d))},
			cognition.Node{ID: id + "name", Type: "data.expression", Config: json.RawMessage(fmt.Sprintf(`{"expr":"\"n%d\"","type":"string"}`, i))})
		edges = append(edges, edge(prev, "then", id, "then"), edge(id+"ms", "value", id, "ms"), edge(id+"name", "value", id, "name"),
			edge(id, "handle", "await", fmt.Sprintf("handle%d", i+1)))
		prev = id
	}
	edges = append(edges, edge(prev, "then", "await", "then"))
	return cognition.Graph{ID: "forkJoin", Nodes: nodes, Edges: edges}
}

func outs(t *testing.T, v any) []string {
	t.Helper()
	list, _ := v.([]any)
	var got []string
	for _, o := range list {
		m, _ := o.(map[string]any)
		s, _ := m["out"].(string)
		got = append(got, s)
	}
	return got
}

// Forge 49d-1: three started graphs take the time of the slowest, and
// Await gives their outputs in order.
func TestStartAndAwaitAllRunSideBySide(t *testing.T) {
	e, _ := parallelEngine(t)
	g := forkJoin(t, e, []int{200, 300, 200}, `{"count":3,"need":"all"}`)
	start := time.Now()
	res, err := e.Run(RunArgs{ServiceArgs: args(), Graph: &g, Event: "test.start"})
	took := time.Since(start)
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(outs(t, res.Outputs["outputs"])); got != "[n0 n1 n2]" {
		t.Errorf("outputs = %s (%v)", got, res.Outputs)
	}
	if took < 300*time.Millisecond || took > 650*time.Millisecond {
		t.Errorf("took %s, want about the slowest's 300ms, not the sum's 700ms", took)
	}
}

// Need any leaves with the first to end and cancels the rest.
func TestAwaitAnyCancelsTheRest(t *testing.T) {
	e, n := parallelEngine(t)
	g := forkJoin(t, e, []int{5000, 50}, `{"count":2,"need":"any"}`)
	start := time.Now()
	res, err := e.Run(RunArgs{ServiceArgs: args(), Graph: &g, Event: "test.start"})
	if err != nil {
		t.Fatal(err)
	}
	if time.Since(start) > 2*time.Second || fmt.Sprint(res.Outputs["first"]) != "1" {
		t.Errorf("first = %v after %s", res.Outputs["first"], time.Since(start))
	}
	results, _ := res.Outputs["results"].([]any)
	if r, _ := results[0].(map[string]any); r["done"] != false {
		t.Errorf("the slow branch = %v", r)
	}
	deadline := time.Now().Add(2 * time.Second)
	for n.cut.Load() != 1 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if n.cut.Load() != 1 {
		t.Errorf("%d naps cut short, want the slow one", n.cut.Load())
	}
}

// A timeout leaves by Timed out and cancels what still runs.
func TestAwaitTimesOut(t *testing.T) {
	e, n := parallelEngine(t)
	g := forkJoin(t, e, []int{5000}, `{"count":1,"timeoutSeconds":0.1}`)
	res, err := e.Run(RunArgs{ServiceArgs: args(), Graph: &g, Event: "test.start"})
	if err != nil || res.Outputs["exit"] != "timedOut" {
		t.Fatalf("exit = %v, %v", res.Outputs, err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for n.cut.Load() != 1 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if n.cut.Load() != 1 {
		t.Error("the timed out branch was not cancelled")
	}
}

// Branches carry the run's context: a sandboxed run's stay sandboxed.
func TestBranchesStaySandboxed(t *testing.T) {
	e, _ := parallelEngine(t)
	g := forkJoin(t, e, []int{10, 10}, `{"count":2}`)
	a := args()
	a.Ctx = WithSandbox(a.Ctx, Sandbox{Stub: true})
	res, err := e.Run(RunArgs{ServiceArgs: a, Graph: &g, Event: "test.start"})
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(outs(t, res.Outputs["outputs"])); got != "[n0+sandbox n1+sandbox]" {
		t.Errorf("outputs = %s", got)
	}
}

// A cancelled run cancels its branches, and nothing outlives the run.
func TestCancelledRunCancelsItsBranches(t *testing.T) {
	e, n := parallelEngine(t)
	g := forkJoin(t, e, []int{5000, 5000}, `{"count":2}`)
	a := args()
	ctx, cancel := context.WithTimeout(a.Ctx, 100*time.Millisecond)
	defer cancel()
	a.Ctx = ctx
	start := time.Now()
	if _, err := e.Run(RunArgs{ServiceArgs: a, Graph: &g, Event: "test.start"}); err == nil {
		t.Fatal("a cancelled run succeeded")
	}
	if time.Since(start) > 2*time.Second {
		t.Errorf("the run took %s after its cancellation", time.Since(start))
	}
	deadline := time.Now().Add(2 * time.Second)
	for n.cut.Load() != 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if n.cut.Load() != 2 {
		t.Errorf("%d branches cancelled, want 2", n.cut.Load())
	}
}

// parallelGraph runs Parallel over items with the given config.
func parallelGraph(t *testing.T, e *Engine, items []any, config map[string]any) cognition.Graph {
	t.Helper()
	g, _ := e.Graph(args(), "item")
	in, out := cognition.SignatureOf(g, e.NodeTypes())
	config["graph"], config["inputs"], config["outputs"] = "item", in, out
	cfg, _ := json.Marshal(config)
	list, _ := json.Marshal(items)
	nodes := []cognition.Node{{ID: "start", Type: "test.start"}, {ID: "par", Type: "flow.parallel", Config: cfg},
		{ID: "items", Type: "data.expression", Config: mustJSON(map[string]any{"expr": string(list), "type": "json"})},
		{ID: "ms", Type: "data.expression", Config: json.RawMessage(`{"expr":"100","type":"number"}`)},
		{ID: "ret", Type: "flow.return", Config: json.RawMessage(`{"outputs": [{"id": "results", "type": "json"}, {"id": "errors", "type": "json"}]}`)}}
	edges := []cognition.Edge{edge("start", "then", "par", "then"), edge("items", "value", "par", "items"), edge("ms", "value", "par", "ms"),
		edge("par", "then", "ret", "then"), edge("par", "results", "ret", "results")}
	if config["catch"] == true {
		nodes = append(nodes, cognition.Node{ID: "ret2", Type: "flow.return", Config: json.RawMessage(`{"outputs": [{"id": "results", "type": "json"}, {"id": "errors", "type": "json"}]}`)})
		edges = append(edges, edge("par", "errors", "ret", "errors"), edge("par", "failed", "ret2", "then"), edge("par", "results", "ret2", "results"), edge("par", "errors", "ret2", "errors"))
	}
	return cognition.Graph{ID: "par", Nodes: nodes, Edges: edges}
}

// Parallel runs a graph per item at most Limit at once, in the items'
// order; a failure fails the run unless caught.
func TestParallelMapsAGraphOverItems(t *testing.T) {
	e, _ := parallelEngine(t)
	g := parallelGraph(t, e, []any{"a", "b", "c", "d"}, map[string]any{"limit": 2})
	start := time.Now()
	res, err := e.Run(RunArgs{ServiceArgs: args(), Graph: &g, Event: "test.start"})
	took := time.Since(start)
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(outs(t, res.Outputs["results"])); got != "[a b c d]" {
		t.Errorf("results = %s", got)
	}
	if took < 200*time.Millisecond || took > 380*time.Millisecond {
		t.Errorf("took %s, want two rounds of 100ms", took)
	}

	g = parallelGraph(t, e, []any{"a", "fail", "c"}, map[string]any{})
	if _, err := e.Run(RunArgs{ServiceArgs: args(), Graph: &g, Event: "test.start"}); err == nil {
		t.Error("a failed item did not fail the run")
	}
	g = parallelGraph(t, e, []any{"a", "fail", "c"}, map[string]any{"catch": true})
	res, err = e.Run(RunArgs{ServiceArgs: args(), Graph: &g, Event: "test.start"})
	if err != nil {
		t.Fatal(err)
	}
	errs, _ := res.Outputs["errors"].([]any)
	if got := fmt.Sprint(outs(t, res.Outputs["results"])); got != "[a  c]" || len(errs) != 3 || errs[0] != "" || errs[1] == "" {
		t.Errorf("caught: results %s, errors %v", got, errs)
	}
}

// The fork and join nodes have effects, so pure kinds refuse them.
func TestForkJoinNodesHaveEffects(t *testing.T) {
	e, _ := parallelEngine(t)
	for _, id := range []string{"flow.start", "flow.await", "flow.parallel"} {
		found := false
		for _, nt := range e.NodeTypes() {
			if nt.ID == id {
				found = nt.Effects
			}
		}
		if !found {
			t.Errorf("%s: missing or without effects", id)
		}
	}
}

func mustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}
