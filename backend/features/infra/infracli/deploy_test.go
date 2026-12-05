package infracli

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/infra"
	infraapply "github.com/SgtFlame/foundation/backend/features/infra/apply"
	"github.com/SgtFlame/foundation/backend/features/live/liveclient"
)

// fakeLive keeps a configuration in memory: puts change the draft, a
// commit moves the head, a plan has one step per pool host unless the
// head was applied, and an apply is done at its second read.
type fakeLive struct {
	cfg      infra.Config
	commands []string
	applied  int
	reads    int
	refuse   bool
}

func (f *fakeLive) Snapshot(_ context.Context, query string, _ json.RawMessage) (json.RawMessage, error) {
	switch query {
	case "infra.config":
		return json.Marshal(f.cfg)
	case "infra.applyOf":
		f.reads++
		st := infraapply.ApplyRunning
		if f.reads > 1 {
			st = infraapply.ApplyDone
			f.applied = f.cfg.Head
		}
		return json.Marshal(infraapply.Apply{ID: "p1", Status: st, Steps: []infraapply.StepState{{Step: infra.Step{ID: "host:westus2/main/1"}, Status: st}}})
	}
	return json.RawMessage(`null`), nil
}

func (f *fakeLive) Send(_ context.Context, cmd liveclient.Command) (liveclient.Reply, error) {
	f.commands = append(f.commands, cmd.Command)
	switch cmd.Command {
	case "infra.config.put":
		var a struct {
			Kind string
			Item json.RawMessage
		}
		_ = json.Unmarshal(cmd.Args, &a)
		switch a.Kind {
		case "accounts":
			var it infra.Account
			_ = json.Unmarshal(a.Item, &it)
			f.cfg.Draft.Accounts = []infra.Account{it}
		case "sites":
			var it infra.Site
			_ = json.Unmarshal(a.Item, &it)
			f.cfg.Draft.Sites = []infra.Site{it}
		case "hostPools":
			var it infra.HostPool
			_ = json.Unmarshal(a.Item, &it)
			f.cfg.Draft.HostPools = []infra.HostPool{it}
		}
		f.cfg.Rev++
	case "infra.config.commit":
		f.cfg.Head++
		f.cfg.Committed = f.cfg.Rev
	}
	return liveclient.Reply{OK: true}, nil
}

func (f *fakeLive) Call(_ context.Context, call string, _ json.RawMessage) ([]liveclient.Event, error) {
	f.commands = append(f.commands, call)
	p := infra.PlanRecord{ID: "p1", PlanResult: infra.PlanResult{Steps: []infra.Step{}, Refusals: []infra.Refusal{}}}
	if f.applied < f.cfg.Head {
		p.Steps = append(p.Steps, infra.Step{ID: "host:westus2/main/1", Op: infra.OpCreate, Summary: "create host host:westus2/main/1"})
	}
	if f.refuse {
		p.Refusals = append(p.Refusals, infra.Refusal{Resource: "x", Reason: "no"})
	}
	raw, _ := json.Marshal(map[string]any{"content": p})
	return []liveclient.Event{{Event: "result", Data: raw}}, nil
}

func TestDeployTwice(t *testing.T) {
	pollEvery = time.Millisecond
	f := &fakeLive{}
	spec := HostSpec{Account: "azure", Provider: "azure", Connection: "c1", Site: "westus2", Region: "westus2", Pool: "main", Size: "Standard_B2as_v2", Image: "ubuntu-24.04", Count: 1}
	res, err := Deploy(context.Background(), f, spec, true, time.Minute, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Committed || res.Version != 1 || res.Apply == nil || res.Apply.Status != infraapply.ApplyDone {
		t.Fatalf("first run: %+v", res)
	}
	if got := strings.Join(f.commands, " "); got != "infra.config.put infra.config.put infra.config.put infra.config.commit infra.plan infra.apply" {
		t.Fatalf("first run sent %s", got)
	}
	if f.cfg.Draft.HostPools[0].Size != "Standard_B2as_v2" || f.cfg.Draft.Accounts[0].Connection != "c1" || f.cfg.Draft.Sites[0].Region != "westus2" {
		t.Fatalf("draft = %+v", f.cfg.Draft)
	}
	f.commands = nil
	res, err = Deploy(context.Background(), f, spec, true, time.Minute, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if res.Committed || len(res.Plan.Steps) != 0 || res.Apply != nil {
		t.Fatalf("second run: %+v", res)
	}
	if got := strings.Join(f.commands, " "); got != "infra.plan" {
		t.Fatalf("second run sent %s", got)
	}
	// A bigger size changes the pool only, and plans again.
	f.commands = nil
	spec.Size = "Standard_B2als_v2"
	if _, err := Deploy(context.Background(), f, spec, false, time.Minute, io.Discard); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(f.commands, " "); got != "infra.config.put infra.config.commit infra.plan" {
		t.Fatalf("a size change sent %s", got)
	}
}

func TestDeployRefused(t *testing.T) {
	f := &fakeLive{refuse: true}
	spec := HostSpec{Account: "azure", Provider: "azure", Connection: "c1", Site: "westus2", Region: "westus2", Pool: "main", Size: "s", Count: 1}
	if _, err := Deploy(context.Background(), f, spec, true, time.Minute, io.Discard); err == nil || !strings.Contains(err.Error(), "refusal") {
		t.Fatalf("a refused plan = %v", err)
	}
	for _, c := range f.commands {
		if c == "infra.apply" {
			t.Fatal("a refused plan was applied")
		}
	}
}
