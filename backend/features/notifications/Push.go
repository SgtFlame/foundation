package notifications

import (
	"context"
	"net/http"
	"strings"
	"sync/atomic"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/authz"
)

// Push is a notification on its way to people's browsers (forge 68l-1,
// features/notifications/push): what Notify made, or a push alone (the
// notify.push node) for what is not kept in the bell, such as every
// message of a channel for those who asked for all of them.
type Push struct {
	Tenant uint64 `json:"tenant,string"`
	App    string `json:"app,omitempty"`
	// Kind decides the levels it passes: "message" only at All, anything
	// else at Mentions and replies too.
	Kind string `json:"kind,omitempty"`
	// Scope is what a person sets a level for, such as nexusSpace:<id>;
	// empty takes their default.
	Scope string       `json:"scope,omitempty"`
	Title string       `json:"title"`
	Body  string       `json:"body,omitempty"`
	Link  string       `json:"link,omitempty"`
	Key   string       `json:"key,omitempty"`
	To    []PushTarget `json:"to"`
}

// PushTarget is one recipient of a push, with the notification record it
// is for, when there is one (pushed only while it is there and unread).
type PushTarget struct {
	User   string `json:"user"`
	Record string `json:"record,omitempty"`
}

// Pusher hands a push on to be sent; set by the push feature's wiring.
type Pusher func(ctx context.Context, p Push) error

var pusher atomic.Pointer[Pusher]

// SetPusher sets where pushes go (nil: nowhere, as in tests without it).
func SetPusher(fn Pusher) {
	if fn == nil {
		pusher.Store(nil)
		return
	}
	pusher.Store(&fn)
}

// pushOn hands p on, if there is a pusher; a failure is logged, never the
// sender's: the notification is made whether or not its push goes out.
func pushOn(ctx context.Context, p Push) {
	fn := pusher.Load()
	if fn == nil || len(p.To) == 0 {
		return
	}
	if err := (*fn)(ctx, p); err != nil {
		log.Warn(ctx, "handing a push on: %v", err)
	}
}

// SendPush pushes to people's browsers without a notification in the bell
// (forge 68l-1), as args' principal, which needs notification.create in
// its tenant, like Notify.
func SendPush(args features.ServiceArgs, p Push, recipients []string) *features.ServiceResponse {
	ctx := args.Context()
	pr := args.Principal
	if err := authz.Check(ctx, pr, Action, authz.Tenant(pr)).Err(Action, authz.Tenant(pr)); err != nil {
		return args.Fail(authz.Status, err)
	}
	if strings.TrimSpace(p.Title) == "" {
		return args.Fail(http.StatusBadRequest, log.Code("bad_notification").New("a push needs a title"))
	}
	p.Tenant = pr.TenantID
	if p.App == "" && pr.Kind == features.PrincipalApp {
		p.App = pr.App
	}
	seen := map[string]bool{}
	for _, to := range recipients {
		to = strings.TrimSpace(to)
		if to == "" || to == "0" || seen[to] {
			continue
		}
		seen[to] = true
		p.To = append(p.To, PushTarget{User: to})
	}
	pushOn(ctx, p)
	return nil
}
