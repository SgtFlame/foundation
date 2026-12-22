package data_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/live"
	"github.com/SgtFlame/foundation/backend/features/records/data"
)

// Forge 68w-1: a command graph's write that access refuses is shown on the
// page as it is, so it reads as a sentence and names no path or action;
// the fix, which models read, names what is missing.
func TestARefusedWriteReadsAsASentence(t *testing.T) {
	f := setup(t)
	a := args()
	a.Ctx = authz.WithAs(a.Ctx, authz.As{Name: "nobody", Covers: func(string, string) (bool, bool) { return true, false }})
	_, _, problems := data.Write(live.Decision{ServiceArgs: a}, *f.deps, "record.create", "p1", json.RawMessage(`{"entity":"pin","values":{}}`))
	if len(problems) != 1 || problems[0].Code != "forbidden" || problems[0].Message != "You may not do that here" {
		t.Fatalf("refused with %+v", problems)
	}
	if !strings.Contains(problems[0].Fix, "record.create") || strings.Contains(problems[0].Fix, "tenant:") {
		t.Errorf("the fix: %q", problems[0].Fix)
	}
}
