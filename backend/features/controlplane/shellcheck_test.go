package controlplane_test

import (
	"context"
	"encoding/json"
	"os/exec"
	"sync"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/controlplane"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/live"
)

// TestShellcheck (forge 23e-4b): a script's findings come as doc.code's
// markers take them; without shellcheck installed the answer says so.
func TestShellcheck(t *testing.T) {
	if _, err := exec.LookPath("shellcheck"); err != nil {
		t.Skip("shellcheck is not installed")
	}
	r := controlplane.Shellcheck(context.Background(), "#!/usr/bin/env bash\necho $1\nfoo=bar\n")
	if !r.Available || r.Error != "" || len(r.Findings) != 2 {
		t.Fatalf("result: %+v", r)
	}
	f := r.Findings[0]
	if f.Code != "SC2086" || f.Line != 2 || f.Column != 6 || f.Severity != "info" || f.Message == "" {
		t.Fatalf("first finding: %+v", f)
	}
	if r.Findings[1].Code != "SC2034" || r.Findings[1].Severity != "warning" {
		t.Fatalf("second finding: %+v", r.Findings[1])
	}
	// A sourced file is not followed
	if r := controlplane.Shellcheck(context.Background(), "#!/usr/bin/env bash\n# shellcheck source=lib.sh\nsource ./lib.sh\n"); len(r.Findings) != 0 {
		t.Fatalf("source: %+v", r)
	}

	old := controlplane.ShellcheckPath
	controlplane.ShellcheckPath = "no-such-shellcheck"
	defer func() { controlplane.ShellcheckPath = old }()
	if r := controlplane.Shellcheck(context.Background(), "echo hi\n"); r.Available || len(r.Findings) != 0 {
		t.Fatalf("without shellcheck: %+v", r)
	}
}

// TestShellcheckQuery: infra.shellcheck checks the record's content, and
// again once it changes.
func TestShellcheckQuery(t *testing.T) {
	if _, err := exec.LookPath("shellcheck"); err != nil {
		t.Skip("shellcheck is not installed")
	}
	s := newStack(t)
	id := s.create(controlplane.EntityScript, map[string]any{"title": "Lint me", "content": "#!/usr/bin/env bash\necho $1\n"})
	reg := extensions.NewRegistry()
	reg.Declare(live.Queries)
	controlplane.ContributeShellcheck(reg)
	q := live.Queries.All(reg)[0]
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f := &feed{ctx: ctx, store: s.p, params: json.RawMessage(`{"id":"` + id + `"}`)}
	go func() { _ = q.Run(f) }()
	until(t, "the first findings", func() bool {
		r := f.last()
		return len(r.Findings) == 1 && r.Findings[0].Code == "SC2086"
	})
	s.set(controlplane.EntityScript, id, map[string]any{"content": "#!/usr/bin/env bash\necho \"$1\"\n"})
	until(t, "no findings after the fix", func() bool {
		r := f.last()
		return r.Available && len(r.Findings) == 0
	})
}

type feed struct {
	ctx    context.Context
	store  live.Store
	params json.RawMessage
	mu     sync.Mutex
	value  json.RawMessage
}

func (f *feed) Args() features.ServiceArgs {
	return controlplane.RootArgs(features.ServiceArgs{Ctx: f.ctx})
}
func (f *feed) Context() context.Context { return f.ctx }
func (f *feed) Params() json.RawMessage  { return f.params }
func (f *feed) Store() live.Store        { return f.store }
func (f *feed) Snapshot(data any, _ live.Position) {
	raw, _ := json.Marshal(data)
	f.mu.Lock()
	f.value = raw
	f.mu.Unlock()
}
func (f *feed) Change(d live.Delta, _ live.Position) {
	f.mu.Lock()
	f.value = d.Value
	f.mu.Unlock()
}
func (f *feed) last() controlplane.ShellcheckResult {
	f.mu.Lock()
	defer f.mu.Unlock()
	var r controlplane.ShellcheckResult
	_ = json.Unmarshal(f.value, &r)
	return r
}
