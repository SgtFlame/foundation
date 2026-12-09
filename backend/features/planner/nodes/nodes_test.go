package plannernodes_test

import (
	"context"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/cognition"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	plannernodes "github.com/SgtFlame/foundation/backend/features/planner/nodes"
)

// Plan schedule reads record-shaped values (numbers as floats, missing
// fields) and gives plain JSON values.
func TestPlanNode(t *testing.T) {
	reg := extensions.NewRegistry()
	plannernodes.Contribute(reg)
	var nt cognition.NodeType
	for _, n := range cognition.Nodes.All(reg) {
		if n.ID == plannernodes.PlanID {
			nt = n
		}
	}
	if problems := cognition.MetaProblems(nt); len(problems) > 0 {
		t.Fatalf("metadata: %v", problems)
	}
	x := &cognition.Exec{ServiceArgs: features.ServiceArgs{Ctx: context.Background(), Principal: features.LocalPrincipal()}}
	out, _, err := nt.Run(x, cognition.Values{
		"now":     "2026-12-07T14:00:00Z",
		"profile": map[string]any{"zone": "America/Chicago", "planDays": 7.0},
		"busy":    []any{map[string]any{"start": "2026-12-07T15:00:00Z", "end": "2026-12-07T16:00:00Z", "meeting": true}},
		"tasks": []any{
			map[string]any{"id": "a", "title": "Report", "estimateMinutes": 90.5, "priority": "high"},
			map[string]any{"id": "b", "title": "Review", "estimateMinutes": 30.0, "blockedBy": []any{"a"}},
			map[string]any{"id": "c", "title": "Someday"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	blocks, tasks := out["blocks"].([]any), out["tasks"].([]any)
	if len(blocks) != 2 || len(tasks) != 3 {
		t.Fatalf("blocks %v tasks %v", blocks, tasks)
	}
	first := blocks[0].(map[string]any)
	if first["task"] != "a" || first["start"] != "2026-12-07T16:10:00Z" || first["end"] != "2026-12-07T17:40:00Z" {
		t.Fatalf("first block %v", first)
	}
	s := out["summary"].(map[string]any)
	if s["scheduled"] != 2 || s["unplanned"] != 1 || s["plannedMinutes"] != 120 {
		t.Fatalf("summary %v", s)
	}
	if _, _, err := nt.Run(x, cognition.Values{"now": "monday"}); err == nil {
		t.Fatal("a bad now is refused")
	}
}
