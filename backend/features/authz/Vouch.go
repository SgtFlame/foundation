package authz

import (
	"context"
	"sync"

	"github.com/SgtFlame/foundation/backend/features"
)

// A Voucher allows one action that the grants deny, for a reason of the
// feature that registered it (forge 68s-2: a Nexus space vouches
// volume.read on the Volumes it attaches for those who read the space).
// It answers the reason it allows, or false. It must be cheap, never
// widen beyond its own action, and never call Check for the same action
// on a context that still vouches (use WithoutVouchers).
type Voucher func(ctx context.Context, p features.Principal, resource string) (reason string, ok bool)

var (
	vouchMu  sync.RWMutex
	vouchers = map[string]map[string]Voucher{} // action → id → voucher
)

// Vouch registers v for action under id, replacing what id held before (a
// server set up again in one process, as tests do). Only actions of the
// read class should be vouched for. A nil v removes id's.
func Vouch(action, id string, v Voucher) {
	vouchMu.Lock()
	defer vouchMu.Unlock()
	if v == nil {
		delete(vouchers[action], id)
		return
	}
	if vouchers[action] == nil {
		vouchers[action] = map[string]Voucher{}
	}
	vouchers[action][id] = v
}

type noVouch struct{}

// WithoutVouchers is ctx deciding by grants alone: where a person must
// hold the action themselves (attaching a Volume to a space needs its
// reader's own grant, not one another space vouches for).
func WithoutVouchers(ctx context.Context) context.Context {
	return context.WithValue(ctx, noVouch{}, true)
}

func vouched(ctx context.Context, p features.Principal, action, resource string) (string, bool) {
	if ctx == nil || ctx.Value(noVouch{}) != nil || p.Kind == features.PrincipalAnonymous || p.Kind == features.PrincipalSubmitter {
		return "", false
	}
	vouchMu.RLock()
	vs := make([]Voucher, 0, len(vouchers[action]))
	for _, v := range vouchers[action] {
		vs = append(vs, v)
	}
	vouchMu.RUnlock()
	if len(vs) == 0 {
		return "", false
	}
	inner := WithoutVouchers(ctx)
	for _, v := range vs {
		if reason, ok := v(inner, p, resource); ok {
			return reason, true
		}
	}
	return "", false
}
