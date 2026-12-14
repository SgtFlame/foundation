package assignments_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/assignments"
	"github.com/SgtFlame/foundation/backend/features/controlplane"
	"github.com/SgtFlame/foundation/backend/features/controlplane/controlplanetest"
	"github.com/SgtFlame/foundation/backend/features/controlplane/ctl"
	"github.com/SgtFlame/foundation/backend/features/live/bus"
	"github.com/SgtFlame/foundation/backend/features/records/data"
)

// controlPlane seeds the infrastructure app into the root tenant and runs
// the control plane's followers and the placed workers' followers, as
// serve --control-plane does.
func (f *fixture) controlPlane() *ctl.Control {
	f.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	f.t.Cleanup(cancel)
	if err := controlplane.SeedApp(features.ServiceArgs{Ctx: ctx}, f.p, f.svc, f.bus); err != nil {
		f.t.Fatal(err)
	}
	c := &ctl.Control{NC: f.srv.Conn(), JS: f.srv.JS()}
	cd := controlplane.Deps{Projections: f.p, Data: *f.data, Bus: f.bus, Control: c, Sweep: 200 * time.Millisecond}
	if err := controlplane.Start(ctx, func() controlplane.Deps { return cd }); err != nil {
		f.t.Fatal(err)
	}
	wd := assignments.WorkerDeps{Projections: f.p, Data: *f.data, Bus: f.bus}
	if err := assignments.StartWorkers(ctx, func() assignments.WorkerDeps { return wd },
		func() ([]uint64, error) { return []uint64{features.LocalTenantID, features.RootTenantID}, nil }, 300*time.Millisecond); err != nil {
		f.t.Fatal(err)
	}
	return c
}

// root makes a record in the root tenant as its service principal.
func (f *fixture) root(entity string, values map[string]any) string {
	f.t.Helper()
	raw, _ := json.Marshal(map[string]any{"entity": entity, "values": values})
	res := f.bus.Execute(bus.Request{ServiceArgs: controlplane.RootArgs(features.ServiceArgs{Ctx: context.Background()}), ID: fmt.Sprintf("r%d", f.n.Add(1)), Type: "record.create", Args: raw})
	if res.Common.Code >= 300 {
		f.t.Fatalf("create %s: %s %+v", entity, res.Common.Message, res.Problems)
	}
	return res.Target
}

func (f *fixture) rootGet(entity, id string) map[string]any {
	r, _, err := data.Get(controlplane.RootArgs(features.ServiceArgs{Ctx: context.Background()}), *f.data, entity, id)
	if err != nil || r == nil {
		return nil
	}
	out := map[string]any{}
	for k, v := range r {
		var x any
		_ = json.Unmarshal(v, &x)
		out[k] = x
	}
	return out
}

func workerOf(k map[string]any) map[string]any {
	w, _ := k["worker"].(map[string]any)
	return w
}

// Forge 49i-2: a placed child gets a container on a worker pool that
// serves its tenant (an infraInstance with a serve unit taking only its
// queue, which reaches the host's desired state), reports its worker's
// health, and loses it when it ends; a second child waits while the pool
// is full and gets the freed slot.
func TestPlacedChildGetsAContainer(t *testing.T) {
	f := setup(t)
	f.chat.hold(false)
	c := f.controlPlane()
	ctx := context.Background()
	host := f.root(controlplane.EntityHost, map[string]any{"name": "lxd1", "provider": "lxd"})
	prof := f.root(controlplane.EntityProfile, map[string]any{"name": "worker", "kind": "container", "image": "ubuntu/24.04"})
	f.root(controlplane.EntityWorkerPool, map[string]any{"name": "workers", "host": host, "profile": prof, "tenants": []uint64{features.LocalTenantID},
		"flags": map[string]any{"db": "postgres://db/axiom", "app-db": "postgres://db/app"}, "channel": "stable", "maxWorkers": 1})

	f.chat.route("## Assignment: Parent job",
		toolCall("assignments.spawn", spawn("Heavy A", `,"costUsd":0.5,"placement":"container"`)),
		toolCall("assignments.spawn", spawn("Heavy B", `,"costUsd":0.5,"placement":"container"`)),
		toolCall("assignments.wait", `{"for":"children"}`),
		say("Spawned them."),
		toolCall("assignments.finish", `{"result":"both done"}`), say("Done."),
	)
	f.chat.route("## Assignment: Heavy A", toolCall("assignments.finish", `{"result":"A crunched"}`), say("Finished."))
	f.chat.route("## Assignment: Heavy B", toolCall("assignments.finish", `{"result":"B crunched"}`), say("Finished."))
	id := f.give(f.agent("Scout", ""), map[string]any{"title": "Parent job"})
	ka, kb := id+"-k1", id+"-k2"
	ia := assignments.WorkerInstance(features.LocalTenantID, ka)

	// A gets the pool's one slot: its container and serve unit
	eventually(t, "A's worker starting", 15*time.Second, func() bool {
		w := workerOf(f.get(assignments.EntityAssignment, ka))
		return w["state"] == "starting" && w["instance"] == ia && w["host"] == host && w["pool"] == "workers"
	})
	inst := f.rootGet(controlplane.EntityInstance, ia)
	unit := f.rootGet(controlplane.EntityUnit, ia+"-u")
	if inst["host"] != host || inst["profile"] != prof || inst["status"] != "running" || inst["kind"] != "container" {
		t.Fatalf("A's instance: %v", inst)
	}
	cfg, _ := unit["config"].(map[string]any)
	if unit["kind"] != "serve" || unit["instance"] != ia || unit["channel"] != "stable" || cfg["jobs-queues"] != "placed-"+ka || cfg["db"] != "postgres://db/axiom" {
		t.Fatalf("A's unit: %v", unit)
	}
	eventually(t, "the host's desired state lists A's container", 10*time.Second, func() bool {
		raw, ok, _ := c.Desired(ctx, ctl.Target{Kind: ctl.KindHost, ID: host})
		return ok && strings.Contains(string(raw), ia)
	})
	// B waits: the pool is full
	eventually(t, "B waiting for room", 15*time.Second, func() bool {
		w := workerOf(f.get(assignments.EntityAssignment, kb))
		return w["state"] == "waiting" && strings.Contains(fmt.Sprint(w["problem"]), "full")
	})
	if f.rootGet(controlplane.EntityInstance, assignments.WorkerInstance(features.LocalTenantID, kb)) != nil {
		t.Fatal("B got a container past the pool's most")
	}

	// A's container comes up: its daemon beats, its serve takes its queue
	agent := &controlplanetest.FakeDaemon{C: c, Target: ctl.Target{Kind: ctl.KindInstance, ID: ia}}
	if err := agent.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer agent.Stop()
	agent.Beat(ctx, 300*time.Millisecond)
	eventually(t, "A's worker up", 15*time.Second, func() bool {
		return workerOf(f.get(assignments.EntityAssignment, ka))["state"] == "up"
	})
	f.worker("worker-a", "placed-"+ka)
	f.statusIs(ka, "done")
	eventually(t, "A's container removed", 15*time.Second, func() bool {
		i := f.rootGet(controlplane.EntityInstance, ia)
		return i["status"] == "absent" && f.rootGet(controlplane.EntityUnit, ia+"-u") == nil &&
			workerOf(f.get(assignments.EntityAssignment, ka))["state"] == "removed"
	})
	agent.StopBeating()

	// B gets the freed slot and runs
	ib := assignments.WorkerInstance(features.LocalTenantID, kb)
	eventually(t, "B's worker starting", 15*time.Second, func() bool {
		return workerOf(f.get(assignments.EntityAssignment, kb))["state"] == "starting" && f.rootGet(controlplane.EntityInstance, ib) != nil
	})
	f.worker("worker-b", "placed-"+kb)
	f.statusIs(kb, "done")
	if a := f.statusIs(id, "done"); a["result"] != "both done" {
		t.Fatalf("the parent: %v", a)
	}
	var texts []string
	for _, e := range f.journal(ka) {
		texts = append(texts, fmt.Sprint(e["text"]))
	}
	j := strings.Join(texts, "\n")
	if !strings.Contains(j, "Its worker is starting on "+host) || !strings.Contains(j, "Its worker is up") || !strings.Contains(j, "Its worker was removed") {
		t.Fatalf("A's journal: %s", j)
	}
}

// A tenant no pool serves is refused a worker, and says so.
func TestNoPoolRefusesAWorker(t *testing.T) {
	f := setup(t)
	f.chat.hold(false)
	f.controlPlane()
	f.chat.route("## Assignment: Parent job",
		toolCall("assignments.spawn", spawn("Heavy", `,"costUsd":0.5,"placement":"container"`)),
		toolCall("assignments.wait", `{"for":"children"}`), say("Spawned it."))
	id := f.give(f.agent("Scout", ""), map[string]any{"title": "Parent job"})
	eventually(t, "the child refused a worker", 15*time.Second, func() bool {
		w := workerOf(f.get(assignments.EntityAssignment, id+"-k1"))
		return w["state"] == "refused" && strings.Contains(fmt.Sprint(w["problem"]), "no worker pool")
	})
}
