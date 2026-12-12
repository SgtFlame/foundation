package assignments_test

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/assignments"
	"github.com/SgtFlame/foundation/backend/features/jobs"
	"github.com/SgtFlame/foundation/backend/features/live/bus"
	"github.com/SgtFlame/foundation/backend/features/live/project"
	"github.com/nats-io/nats.go/jetstream"
)

// worker starts a second process that takes only the named queues' jobs:
// its own NATS connection, projections, bus and runner over the shared
// JetStream, as cli assignments worker runs one.
func (f *fixture) worker(name string, queues ...string) *jobs.Runner {
	f.t.Helper()
	nc, err := f.srv.Connect(name)
	if err != nil {
		f.t.Fatal(err)
	}
	js, err := jetstream.New(nc)
	if err != nil {
		f.t.Fatal(err)
	}
	p := project.New(js, f.reg)
	b := bus.New(p)
	b.Resolve = f.bus.Resolve
	r := jobs.New(jobs.Deps{Projections: p, Bus: b, Engine: f.eng, Config: jobSettings{}},
		jobs.Options{Name: name, AckWait: 5 * time.Second, Discover: 200 * time.Millisecond, Queues: queues})
	f.t.Cleanup(func() { r.Close(); p.Close(); nc.Close() })
	if err := r.Serve(features.LocalTenantID); err != nil {
		f.t.Fatal(err)
	}
	return r
}

func (f *fixture) job(id string) jobs.Job {
	v, _, _ := f.p.Get(context.Background(), features.LocalTenantID, jobs.Projector, jobs.TargetType+"."+id)
	var j jobs.Job
	_ = json.Unmarshal(v.Value, &j)
	return j
}

// Forge 49i-1: a child spawned with placement container runs its turns
// only on its own worker; until one takes its placed queue it waits, and
// its parent's turns stay on the tenant's runners. Its end still wakes
// the parent.
func TestPlacedChildRunsOnItsWorker(t *testing.T) {
	f := setup(t)
	f.chat.hold(false)
	f.chat.route("## Assignment: Parent job",
		toolCall("assignments.spawn", spawn("Heavy", `,"costUsd":0.5,"placement":"container"`)),
		toolCall("assignments.wait", `{"for":"children"}`),
		say("Spawned it."),
		toolCall("assignments.finish", `{"result":"Heavy work done"}`), say("Done."),
	)
	f.chat.route("## Assignment: Heavy", toolCall("assignments.finish", `{"result":"crunched"}`), say("Finished."))
	id := f.give(f.agent("Scout", ""), map[string]any{"title": "Parent job"})
	kid := id + "-k1"
	queue := "placed-" + kid
	eventually(t, "the placed child", 15*time.Second, func() bool {
		k := f.get(assignments.EntityAssignment, kid)
		return k != nil && k["queue"] == queue && k["placement"] == "container"
	})
	// Its first turn is handed to its queue and waits there
	eventually(t, "its turn handed on", 15*time.Second, func() bool {
		return f.job("asg-"+kid+"-t1-p").Queue == queue
	})
	time.Sleep(1500 * time.Millisecond)
	if k := f.get(assignments.EntityAssignment, kid); fmt.Sprint(k["turn"]) != "0" || k["status"] != "planning" {
		t.Fatalf("the child ran with no worker: %v", k)
	}
	if j := f.job("asg-" + kid + "-t1"); len(j.Runs) != 1 || j.Runs[0].Runner != "runner" {
		t.Fatalf("the hand-off: %+v", j)
	}

	f.worker("w1", queue)
	k := f.statusIs(kid, "done")
	if k["result"] != "crunched" {
		t.Fatalf("the child: %v", k)
	}
	// The turn's job ends a moment after the turn's own end (compaction comes last)
	eventually(t, "its turn's job done", 10*time.Second, func() bool {
		return f.job("asg-"+kid+"-t1-p").Status == jobs.StatusDone
	})
	if j := f.job("asg-" + kid + "-t1-p"); len(j.Runs) != 1 || j.Runs[0].Runner != "w1" || j.Status != jobs.StatusDone {
		t.Fatalf("its turn ran on %+v", j)
	}
	a := f.statusIs(id, "done")
	if a["result"] != "Heavy work done" {
		t.Fatalf("the parent: %v", a)
	}
	if j := f.job("asg-" + id + "-t1"); len(j.Runs) == 0 || j.Runs[0].Runner != "runner" {
		t.Fatalf("the parent's turn ran on %+v", j)
	}

	// An unknown placement is refused
	res := f.doAs(user(ana), "assignments.agent.spawn", id, map[string]any{"title": "X", "goal": "x", "placement": "moon"})
	if res.Common.Code < 300 {
		t.Fatalf("placement moon: %+v", res)
	}
}
