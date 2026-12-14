package assignments_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/apps/installs"
	"github.com/SgtFlame/foundation/backend/features/assignments"
	"github.com/nats-io/nats.go"
)

// Forge 49a-3: every model call and tool call of a turn is kept in the
// assignment's transcript, in order and whole, readable by its askers but
// not by others; while the turn runs, a live view of the call under way
// is published on the app's live topic, keyed by the assignment.
func TestTranscript(t *testing.T) {
	f := setup(t)
	var mu sync.Mutex
	var views []map[string]any
	sub, err := f.srv.Conn().Subscribe(installs.EphemeralSubject(features.LocalTenantID, assignments.AppID, "live", "*"), func(m *nats.Msg) {
		var s struct{ Value map[string]any }
		_ = json.Unmarshal(m.Data, &s)
		mu.Lock()
		views = append(views, s.Value)
		mu.Unlock()
	})
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Unsubscribe()

	f.chat.hold(false)
	f.chat.push(
		toolCall("assignments.addStep", `{"text":"Find podcasts"}`),
		toolCall("assignments.finish", `{"result":"Five podcasts"}`),
		say("Done."),
	)
	id := f.give(f.agent("Scout", ""), nil)
	f.status(id, "done", 1)

	read := func(as features.ServiceArgs) ([]map[string]any, string) {
		raw, _ := json.Marshal(map[string]any{"assignment": id})
		v, _, failed := f.subs.Once(as, "assignments.transcript", raw)
		if failed != nil {
			return nil, failed.Message
		}
		b, _ := json.Marshal(v)
		var out struct{ Calls []map[string]any }
		_ = json.Unmarshal(b, &out)
		return out.Calls, ""
	}
	calls, msg := read(user(ana))
	if msg != "" {
		t.Fatalf("the transcript: %s", msg)
	}
	var kinds []string
	for _, c := range calls {
		kinds = append(kinds, fmt.Sprintf("%v:%v", c["kind"], c["seq"]))
	}
	if got := strings.Join(kinds, " "); got != "model:1 tool:2 model:3 tool:4 model:5" {
		t.Fatalf("the transcript's calls: %s\n%v", got, calls)
	}
	first := calls[0]
	if !strings.Contains(fmt.Sprint(first["system"]), "lasting assignment") || !strings.Contains(fmt.Sprint(first["messages"]), "Find five podcasts") ||
		!strings.Contains(fmt.Sprint(first["tools"]), "assignments_addStep") || !strings.Contains(fmt.Sprint(first["args"]), "assignments_addStep") || first["status"] != "ok" {
		t.Fatalf("the first model call: %v", first)
	}
	if tool := calls[1]; tool["tool"] != "assignments.addStep" || tool["status"] != "done" || !strings.Contains(fmt.Sprint(tool["args"]), "Find podcasts") {
		t.Fatalf("the first tool call: %v", tool)
	}
	if second := calls[2]; second["system"] != "" || !strings.Contains(fmt.Sprint(second["messages"]), "results") {
		t.Fatalf("the second model call holds only what was new: %v", second)
	}
	if last := calls[4]; last["reply"] != "Done." {
		t.Fatalf("the last model call: %v", last)
	}
	// one turn's calls alone
	raw, _ := json.Marshal(map[string]any{"assignment": id, "turn": 2})
	if v, _, failed := f.subs.Once(user(ana), "assignments.transcript", raw); failed != nil || strings.Contains(fmt.Sprint(v), "model") {
		t.Fatalf("turn 2 has no calls: %v %v", v, failed)
	}
	// someone who may not read the assignment sees none of it
	if calls, _ := read(user(bo)); len(calls) != 0 {
		t.Fatalf("bo read its transcript: %v", calls)
	}
	// nothing but its agent records calls
	f.refused(user(ana), "assignments.turn.call", id, map[string]any{"turn": 1, "call": map[string]any{"kind": "model", "seq": 9}}, "may not")

	eventually(t, "a live view", 5*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		for _, v := range views {
			if fmt.Sprint(v["turn"]) == "1" && strings.Contains(fmt.Sprint(v["running"]), "assignments.") {
				return true
			}
		}
		return false
	})
}
