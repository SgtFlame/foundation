package jobs_test

import (
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/live/bus"
	"github.com/SgtFlame/foundation/backend/features/logging"
	"github.com/SgtFlame/foundation/backend/features/metrics"
	"github.com/SgtFlame/foundation/backend/features/services"
)

type makeArgs struct {
	features.ServiceArgs
	ID string
}

type makeResponse struct{ Common features.ServiceResponse }

// A request through a service in another process, a command there, what
// folds and follows it, and the job it enqueued are one tree (forge 72e-1).
func TestStepsOfARequestAreOneTree(t *testing.T) {
	f := setup(t, fast)
	f.memos()
	f.start("a", time.Second)
	srv, err := services.Serve(f.srv.Conn(), "maker", map[string]services.Handler{"Make": services.Unary(func(a makeArgs) makeResponse {
		res := f.bus.Execute(bus.Request{ServiceArgs: a.ServiceArgs, ID: "make-" + a.ID, Type: "memo.make", Target: a.ID, Args: json.RawMessage(`{"reject":false}`)})
		return makeResponse{Common: res.Common}
	})}, services.TrustHeaders())
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Stop()

	var mu sync.Mutex
	var parts []metrics.Part
	k := &metrics.Keeper{Store: func(p metrics.Part) { mu.Lock(); parts = append(parts, p); mu.Unlock() }}
	k.Set(metrics.Keeping{Otherwise: time.Nanosecond})
	metrics.UseKeeper(k)
	defer metrics.UseKeeper(nil)

	a := args()
	a.Ctx = logging.WithContext(a.Context(), logging.Trace("trace-of-one").Tenant("1"))
	ctx, whole := metrics.Begin(a.Ctx, metrics.KindRequest, "POST /memos")
	a.Ctx = ctx
	resp := services.Call[makeResponse](&services.Client{NC: f.srv.Conn()}, "maker", "Make", makeArgs{ServiceArgs: a, ID: "m1"})
	if resp.Common.Code != 200 {
		t.Fatalf("made with %+v", resp.Common)
	}
	whole.End("ok")
	f.hits.wait(t, "after", 1, 5*time.Second)

	type step struct {
		metrics.Timed
		part int
	}
	want := []string{"job work", "node test.hit", "command memo.make", "fold records.record", "follower jobs.outbox", "command job.enqueue", "commit rec", "service maker.Make", "service.call maker.Make", "request POST /memos"}
	var byID map[string]step
	var names []string
	deadline := time.Now().Add(5 * time.Second)
	for {
		byID, names = map[string]step{}, nil
		mu.Lock()
		for i, p := range parts {
			if p.Trace != "trace-of-one" {
				continue
			}
			for _, s := range p.Steps {
				byID[s.ID] = step{s, i}
				names = append(names, s.Kind+" "+s.Name)
			}
		}
		mu.Unlock()
		if !slices.ContainsFunc(want, func(w string) bool { return !slices.Contains(names, w) }) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the trace has\n%s", strings.Join(names, "\n"))
		}
		time.Sleep(50 * time.Millisecond)
	}
	// Every step leads up to the request
	for _, s := range byID {
		at, up := s, 0
		for ; at.Parent != "" && up < 50; up++ {
			next, ok := byID[at.Parent]
			if !ok {
				break
			}
			at = next
		}
		if at.Name != "POST /memos" {
			t.Errorf("%s %s leads up to %s %s", s.Kind, s.Name, at.Kind, at.Name)
		}
	}
}
