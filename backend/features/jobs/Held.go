package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nats-io/nats.go/jetstream"
)

// Due is a job of a restored server that would run at once if its work
// were released (forge 23d-7d): it fell due since the backup, was waiting
// then, or was running when the backup was taken. The server that was lost
// may have run it already.
type Due struct {
	Tenant  uint64 `json:"tenant,string"`
	ID      string `json:"id"`
	App     string `json:"app,omitempty"`
	Graph   string `json:"graph"`
	Trigger string `json:"trigger,omitempty"`
	About   string `json:"about,omitempty"`
	Status  string `json:"status"`
	// At is when it was to run: its runAt or retryAt, else when it was
	// enqueued.
	At         time.Time `json:"at"`
	EnqueuedAt time.Time `json:"enqueuedAt"`
	Attempts   int       `json:"attempts"`
}

// Missed is an On schedule trigger whose times passed while work was held.
type Missed struct {
	Tenant  uint64    `json:"tenant,string"`
	App     string    `json:"app"`
	Trigger string    `json:"trigger"`
	Times   int       `json:"times"`
	Last    time.Time `json:"last"`
	last    uint64
	seqs    []uint64
}

// HeldWork is what a tenant's release would run at once. Read it only
// while no runner serves the tenant.
func HeldWork(ctx context.Context, d Deps, tenant uint64) ([]Due, []Missed, error) {
	due, _, err := dueJobs(ctx, d, tenant)
	if err != nil {
		return nil, nil, err
	}
	missed, _, err := missedTicks(ctx, d, tenant)
	return due, missed, err
}

func dueJobs(ctx context.Context, d Deps, tenant uint64) ([]Due, map[string]Job, error) {
	all, err := unfinished(ctx, d, tenant)
	if err != nil {
		return nil, nil, err
	}
	now := time.Now()
	out, jobs := []Due{}, map[string]Job{}
	for _, j := range all {
		at := j.EnqueuedAt
		switch {
		case j.Status == StatusRetrying && !j.RetryAt.IsZero():
			at = j.RetryAt
		case !j.RunAt.IsZero():
			at = j.RunAt
		}
		if at.After(now) && j.Status != StatusRunning {
			continue
		}
		jobs[j.ID] = j
		out = append(out, Due{Tenant: tenant, ID: j.ID, App: j.App, Graph: j.Graph, Trigger: j.Trigger, About: about(j.Inputs), Status: j.Status, At: at, EnqueuedAt: j.EnqueuedAt, Attempts: j.Attempts})
	}
	slices.SortFunc(out, func(a, b Due) int {
		if c := a.At.Compare(b.At); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out, jobs, nil
}

// about names what a job is about, by its short inputs: two jobs of one
// graph look the same without it.
func about(raw json.RawMessage) string {
	var inputs map[string]any
	_ = json.Unmarshal(raw, &inputs)
	var parts []string
	for k, v := range inputs {
		switch v.(type) {
		case string, float64, bool:
			if s := fmt.Sprint(v); s != "" && len(s) <= 60 {
				parts = append(parts, k+" "+s)
			}
		}
	}
	slices.Sort(parts)
	if len(parts) > 3 {
		parts = parts[:3]
	}
	return strings.Join(parts, ", ")
}

// unfinished are the tenant's jobs that have not ended.
func unfinished(ctx context.Context, d Deps, tenant uint64) ([]Job, error) {
	if err := d.Projections.Settle(ctx, tenant, Projector); err != nil {
		return nil, err
	}
	watching, stop := context.WithCancel(ctx)
	defer stop()
	entries, err := d.Projections.Watch(watching, tenant, Projector, TargetType+".*")
	if err != nil {
		return nil, err
	}
	out := []Job{}
	for e := range entries {
		if e == nil {
			return out, nil // what there was has been read
		}
		var j Job
		if !e.Deleted && json.Unmarshal(e.Value.Value, &j) == nil && !j.Finished() {
			out = append(out, j)
		}
	}
	return nil, errors.Join(ctx.Err(), log.New("the jobs could not be read to their end"))
}

// eachWork calls fn for every message waiting in the tenant's queues.
func eachWork(ctx context.Context, s jetstream.Stream, tenant uint64, fn func(work, *jetstream.RawStreamMsg)) error {
	for seq := uint64(1); ; {
		m, err := s.GetMsg(ctx, seq, jetstream.WithGetMsgSubject(fmt.Sprintf("jobs.%d.run.>", tenant)))
		if errors.Is(err, jetstream.ErrMsgNotFound) {
			return nil
		}
		if err != nil {
			return log.Wrap(err)
		}
		seq = m.Sequence + 1
		var w work
		if json.Unmarshal(m.Data, &w) == nil {
			fn(w, m)
		}
	}
}

// missedTicks are the schedules' ticks waiting in the work queue, by
// trigger.
func missedTicks(ctx context.Context, d Deps, tenant uint64) ([]Missed, jetstream.Stream, error) {
	js, err := d.Projections.JetStreamFor(ctx, tenant)
	if err != nil {
		return nil, nil, log.Wrap(err)
	}
	s, err := js.Stream(ctx, StreamName(tenant))
	if errors.Is(err, jetstream.ErrStreamNotFound) {
		return []Missed{}, nil, nil
	}
	if err != nil {
		return nil, nil, log.Wrap(err)
	}
	found := map[string]*Missed{}
	err = eachWork(ctx, s, tenant, func(w work, m *jetstream.RawStreamMsg) {
		if w.Tick == nil {
			return
		}
		k := w.Tick.App + "/" + w.Tick.Trigger
		x := found[k]
		if x == nil {
			x = &Missed{Tenant: tenant, App: w.Tick.App, Trigger: w.Tick.Trigger}
			found[k] = x
		}
		x.Times, x.Last, x.last = x.Times+1, m.Time.UTC(), m.Sequence
		x.seqs = append(x.seqs, m.Sequence)
	})
	if err != nil {
		return nil, nil, err
	}
	out := []Missed{}
	for _, x := range found {
		out = append(out, *x)
	}
	slices.SortFunc(out, func(a, b Missed) int { return strings.Compare(a.App+"/"+a.Trigger, b.App+"/"+b.Trigger) })
	return out, s, nil
}

// SettleHeld prepares a tenant's release: the jobs drop names are
// canceled, one that was running ended as failed for good, and of the
// schedules' missed times only the last of each trigger runOnce names
// (<app>/<trigger>) is left, since each runs again at its next time. Doing
// it twice changes nothing more.
func SettleHeld(ctx context.Context, d Deps, tenant uint64, drop, runOnce []string) error {
	_, jobs, err := dueJobs(ctx, d, tenant)
	if err != nil {
		return err
	}
	r := &Runner{d: d, ctx: ctx} // only sends commands
	for _, id := range drop {
		j, ok := jobs[id]
		if !ok {
			continue // canceled before
		}
		typ, a := "job.cancel", any(struct{}{})
		if j.Status == StatusRunning {
			typ, a = "job.finish", finishArgs{Attempt: j.Attempts, Outcome: OutcomeDead, Error: "canceled when the server was restored from a backup"}
		}
		if res := r.send(tenant, typ, id, "", "", a); res.Common.Code >= 300 {
			return log.Code("job_not_canceled").Errorf("the job %s cannot be canceled: %s %+v", id, res.Common.Message, res.Problems)
		}
	}
	if err := restartTicks(ctx, d, tenant); err != nil {
		return err
	}
	missed, s, err := missedTicks(ctx, d, tenant)
	if err != nil {
		return err
	}
	for _, m := range missed {
		for _, seq := range m.seqs {
			if seq == m.last && slices.Contains(runOnce, m.App+"/"+m.Trigger) {
				continue
			}
			if err := s.DeleteMsg(ctx, seq); err != nil {
				if _, gone := s.GetMsg(ctx, seq); !errors.Is(gone, jetstream.ErrMsgNotFound) {
					return log.Wrap(err)
				}
			}
		}
	}
	return nil
}
