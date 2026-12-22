package feedback

import (
	"context"
	"fmt"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/live"
	"github.com/SgtFlame/foundation/backend/features/live/project"
	"github.com/SgtFlame/foundation/backend/features/nexus"
	"github.com/SgtFlame/foundation/backend/features/tasks"
)

// Follower is the durable follower of each tenant's tasks.
const Follower = "nexus_feedback"

// Start keeps posts in step with the tasks they became, in every process,
// each tenant's follower shared by them all: a change to a task is sent to
// the posts linked to it, in its own tenant and the global one, and to the
// spaces whose feedback board it is on. A sweep every period (30 s when
// zero) follows tenants made since.
func Start(ctx context.Context, p *project.Projections, deps func() Deps, tenants func() ([]uint64, error), period time.Duration) {
	if period <= 0 {
		period = 30 * time.Second
	}
	served := map[uint64]bool{}
	serve := func() {
		ids, err := tenants()
		if err != nil {
			log.Error(ctx, err, "cannot list the tenants whose tasks to follow")
			return
		}
		for _, t := range ids {
			if t == features.GlobalTenantID || served[t] {
				continue
			}
			if err := p.FollowNew(ctx, t, live.AreaRecords, Follower, "Keeps the status of posts in step with the tasks they became.",
				[]string{fmt.Sprintf("evt.%d.rec.%s.>", t, tasks.EntityTask)}, func(e live.Event) error {
					return deps().Sync(ctx, t, e.Target.ID, e.Seq)
				}); err != nil {
				log.Error(ctx, err, "cannot follow tenant %d's tasks", t)
				continue
			}
			served[t] = true
		}
	}
	serve()
	go func() {
		tick := time.NewTicker(period)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				serve()
			}
		}
	}()
}

// Sync tells the posts linked to a task, and the spaces whose board it is
// on, how it stands now. at is the event that asks, the version of a task
// that is gone. What is sent carries the task's version, so repeating it,
// or an older reading arriving late, changes nothing.
func (d Deps) Sync(ctx context.Context, tenant uint64, item string, at uint64) error {
	d.settle(ctx, tenant)
	t, _, err := d.task(ctx, tenant, item)
	if err != nil {
		return err
	}
	if t.gone {
		if t.rev = at; at == 0 {
			return nil // its deletion's event says so
		}
	}
	for _, in := range []uint64{tenant, features.GlobalTenantID} {
		svc := features.ServiceArgs{Ctx: ctx, Principal: features.ServicePrincipal(in)}
		for _, r := range d.find(svc, nexus.EntityFeedback, map[string]any{"item": item}) {
			if str(r["itemTenant"]) != id(tenant) || str(r["itemEntity"]) != tasks.EntityTask {
				continue
			}
			title, ref, kind := t.Title, t.Ref, t.Kind
			if t.gone { // what it was called stays readable
				title, ref, kind = str(r["title"]), str(r["ref"]), str(r["kind"])
			}
			if err := d.tell(ctx, in, "nexus.feedback.setStatus", str(r["message"]), map[string]any{
				"itemTenant": id(tenant), "itemEntity": tasks.EntityTask, "item": item, "title": title, "ref": ref, "kind": kind, "status": t.Status, "rev": t.rev}); err != nil {
				return err
			}
		}
		if err := d.keep(ctx, in, tenant, t); err != nil {
			return err
		}
	}
	return nil
}

// keep keeps a task in the spaces of tenant in whose board it is on, and
// takes it away from those it left.
func (d Deps) keep(ctx context.Context, in, tenant uint64, t Task) error {
	svc := features.ServiceArgs{Ctx: ctx, Principal: features.ServicePrincipal(in)}
	on := map[string]bool{}
	if !t.gone && t.Project != "" {
		for _, b := range d.find(svc, nexus.EntityFeedbackBoard, map[string]any{"project": t.Project}) {
			if str(b["tenant"]) != id(tenant) {
				continue
			}
			space := str(b["space"])
			on[space] = true
			if err := d.keepItem(ctx, in, tenant, space, t, false); err != nil {
				return err
			}
		}
	}
	for _, r := range d.find(svc, nexus.EntityFeedbackItem, map[string]any{"item": t.ID}) {
		if space := str(r["space"]); str(r["tenant"]) == id(tenant) && !on[space] {
			if err := d.keepItem(ctx, in, tenant, space, t, true); err != nil {
				return err
			}
		}
	}
	return nil
}

func (d Deps) keepItem(ctx context.Context, in, tenant uint64, space string, t Task, gone bool) error {
	return d.tell(ctx, in, "nexus.feedback.keepItem", space+"-"+id(tenant)+"-"+t.ID, map[string]any{
		"space": space, "tenant": id(tenant), "item": t.ID, "title": t.Title, "ref": t.Ref, "kind": t.Kind, "status": t.Status, "rev": t.rev, "gone": gone})
}

// fill keeps every task of a project just made a space's board, and takes
// away those of the board it had.
func (d Deps) fill(ctx context.Context, post Post, tenant uint64, project string) error {
	svc := features.ServiceArgs{Ctx: ctx, Principal: features.ServicePrincipal(tenant)}
	for _, r := range d.find(svc, tasks.EntityTask, map[string]any{"project": project}) {
		if err := d.keepItem(ctx, post.Tenant, tenant, post.Space, d.shape(svc, r), false); err != nil {
			return err
		}
	}
	there := features.ServiceArgs{Ctx: ctx, Principal: features.ServicePrincipal(post.Tenant)}
	for _, r := range d.find(there, nexus.EntityFeedbackItem, map[string]any{"space": post.Space}) {
		if str(r["tenant"]) != id(tenant) {
			continue
		}
		t, _, err := d.task(ctx, tenant, str(r["item"]))
		if err != nil {
			return err
		}
		if t.gone || t.Project != project {
			if err := d.keepItem(ctx, post.Tenant, tenant, post.Space, t, true); err != nil {
				return err
			}
		}
	}
	return nil
}

// tell sends a command as the Nexus app of tenant in. A refusal is final
// (the message was deleted) and only logged; anything else is tried again.
func (d Deps) tell(ctx context.Context, in uint64, command, target string, a any) error {
	args := features.ServiceArgs{Ctx: ctx, Principal: features.AppPrincipal(in, nexus.AppID)}
	fail := d.send(args, command, target, a)
	if fail == nil {
		return nil
	}
	if fail.Code >= 500 || fail.Code == 409 || fail.Code == 429 {
		return log.Code("feedback_not_kept").Errorf("%s %s: %s", command, target, fail.Message)
	}
	log.Warn(ctx, "%s %s was refused: %s", command, target, fail.Message)
	return nil
}
