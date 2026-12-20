package controlplane_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/SgtFlame/foundation/backend/features/controlplane"
	"github.com/SgtFlame/foundation/backend/features/controlplane/controlplanetest"
	"github.com/SgtFlame/foundation/backend/features/controlplane/ctl"
	"github.com/SgtFlame/foundation/backend/features/controlplane/daemon"
)

// TestRuns (forge 23e-5a): a requested run is sent once to its target
// with the signed hash and its arguments (dryRun added); the script's
// structured lines make a card per machine and its plain lines the run's
// output; the run ends done, or failed with the daemon's message; a run of
// an unsigned script, or of a target no daemon answers, is refused.
func TestRuns(t *testing.T) {
	ctx := context.Background()
	s := newStack(t)
	host := s.create(controlplane.EntityHost, map[string]any{"name": "lxd1", "provider": "lxd"})
	ht := ctl.Target{Kind: ctl.KindHost, ID: host}
	fake := &controlplanetest.FakeDaemon{C: s.ctl, Target: ht, Output: []string{
		`::axiom {"machine": "vault", "order": 0, "phase": "updating", "progress": 10}`,
		"plain output",
		`::axiom {"machine": "vault", "phase": "upgrading", "package": {"name": "vault", "from": "1.21.0-1", "to": "1.21.1-1"}}`,
		`::axiom {"machine": "vault", "phase": "done", "progress": 100, "needsReboot": true, "message": "upgraded 1", "line": "vault: upgraded 1"}`,
		`::axiom {"machine": "postgres", "order": 1, "phase": "done", "message": "up to date"}`,
	}}
	if err := fake.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(fake.Stop)
	script := s.create(controlplane.EntityScript, map[string]any{"title": "Maintain", "content": "#!/usr/bin/env bash\nset -euo pipefail\necho hi\n"})
	var hash string
	until(t, "the script is signed", func() bool {
		_ = json.Unmarshal([]byte(s.field(controlplane.EntityScript, script, "hash")), &hash)
		return hash != ""
	})
	run := s.create(controlplane.EntityRun, map[string]any{"title": "Maintenance", "script": script, "targets": []string{ht.Key()},
		"args": map[string]any{"only": []string{"vault"}}, "dryRun": true, "timeoutSeconds": 3600})
	until(t, "the run is done", func() bool { return s.field(controlplane.EntityRun, run, "status") == `"done"` })
	scripts := func() []ctl.Request {
		var out []ctl.Request
		for _, r := range fake.Requests() {
			if r.Verb == "script" {
				out = append(out, r)
			}
		}
		return out
	}
	reqs := scripts()
	if len(reqs) != 1 || reqs[0].Verb != "script" || reqs[0].ID != controlplane.RunRequest(run, ht) {
		t.Fatalf("requests: %+v", reqs)
	}
	var a daemon.ScriptArgs
	_ = json.Unmarshal(reqs[0].Args, &a)
	if a.Hash != hash || string(a.Args) != `{"dryRun":true,"only":["vault"]}` || a.TimeoutSeconds != 3600 {
		t.Fatalf("script args: %+v %s", a, a.Args)
	}
	vault := controlplane.MachineRecord(run, "vault")
	until(t, "vault's card", func() bool {
		return s.field(controlplane.EntityRunMachine, vault, "needsReboot") == "true" && s.field(controlplane.EntityRunMachine, vault, "phase") == `"done"`
	})
	var pkgs []controlplane.Package
	_ = json.Unmarshal([]byte(s.field(controlplane.EntityRunMachine, vault, "packages")), &pkgs)
	if len(pkgs) != 1 || pkgs[0] != (controlplane.Package{Name: "vault", From: "1.21.0-1", To: "1.21.1-1"}) {
		t.Fatalf("vault's packages: %+v", pkgs)
	}
	if got := s.field(controlplane.EntityRunMachine, vault, "lines"); !strings.Contains(got, "vault: upgraded 1") {
		t.Fatalf("vault's lines: %s", got)
	}
	if got := s.field(controlplane.EntityRunMachine, controlplane.MachineRecord(run, "postgres"), "message"); got != `"up to date"` {
		t.Fatalf("postgres's message: %s", got)
	}
	if got := s.field(controlplane.EntityRun, run, "lines"); !strings.Contains(got, "plain output") || strings.Contains(got, "::axiom") {
		t.Fatalf("the run's lines: %s", got)
	}
	if got := s.field(controlplane.EntityRun, run, "outcomes"); got != `{"`+ht.Key()+`":"done"}` {
		t.Fatalf("outcomes: %s", got)
	}

	// A failing target fails the run with its message
	fake.Fail = "the script exited with 1"
	failed := s.create(controlplane.EntityRun, map[string]any{"script": script, "targets": []string{ht.Key()}})
	until(t, "the run failed", func() bool { return s.field(controlplane.EntityRun, failed, "status") == `"failed"` })
	if got := s.field(controlplane.EntityRun, failed, "message"); !strings.Contains(got, "exited with 1") {
		t.Fatalf("message: %s", got)
	}

	// Refused: a script that is not signed, a target nobody answers
	bad := s.create(controlplane.EntityScript, map[string]any{"title": "Bad", "content": "echo no\n"})
	r1 := s.create(controlplane.EntityRun, map[string]any{"script": bad, "targets": []string{ht.Key()}})
	until(t, "an unsigned script's run is refused", func() bool { return s.field(controlplane.EntityRun, r1, "status") == `"refused"` })
	r2 := s.create(controlplane.EntityRun, map[string]any{"script": script, "targets": []string{"host.nobody"}})
	until(t, "a run nobody answers is refused", func() bool { return s.field(controlplane.EntityRun, r2, "status") == `"refused"` })
	if n := len(scripts()); n != 2 {
		t.Fatalf("the daemon had %d requests, want 2", n)
	}
}
