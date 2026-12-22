package wiring

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	foundation "github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/config"
	"github.com/SgtFlame/foundation/backend/features/config/services/configservice"
	configimpl "github.com/SgtFlame/foundation/backend/features/config/services/configservice/impl"
	configproxy "github.com/SgtFlame/foundation/backend/features/config/services/configservice/proxy"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/logging"
	"github.com/SgtFlame/foundation/backend/features/notifications"
	"github.com/SgtFlame/foundation/backend/features/notifications/push"
	"github.com/SgtFlame/foundation/backend/features/records/data"
	"github.com/nats-io/nats.go/jetstream"
)

var pushLog = logging.In("notifications").Tags("push")

// Web push (forge 68l-1): the webpush section, the push.* calls and query,
// every notification handed to the PUSH work queue, and each process
// sending from it.
func init() {
	Register(Feature{
		Name: "webpush",
		Contribute: func(reg *extensions.Registry, env *Env) error {
			push.Contribute(reg, func() push.LiveDeps { return pushLiveDeps(env) })
			return nil
		},
		Start: func(ctx context.Context, env *Env) error {
			if env == nil || env.Identity == nil || env.Identity.JetStream == nil {
				return nil
			}
			d := pushLiveDeps(env)
			notifications.SetPusher(d.Publish)
			go func() {
				if !env.Work.Wait(ctx) { // a restored server's old pushes (forge 23d-7d)
					return
				}
				for {
					if err := push.Serve(ctx, d.Deps); err != nil {
						pushLog.Warn(ctx, "sending pushes: %v", err)
					}
					select {
					case <-ctx.Done():
						return
					case <-time.After(10 * time.Second):
					}
				}
			}()
			return nil
		},
	})
}

// pushJetStream is the services account's JetStream, nil before it is made.
func pushJetStream(env *Env) func() jetstream.JetStream {
	return func() jetstream.JetStream {
		if env == nil || env.Identity == nil || env.Identity.JetStream == nil {
			return nil
		}
		return env.Identity.JetStream()
	}
}

func pushLiveDeps(env *Env) push.LiveDeps {
	js := pushJetStream(env)
	return push.LiveDeps{
		Deps: push.Deps{
			JetStream: js,
			Key:       func(ctx context.Context) (*push.Key, error) { return vapidKey(ctx, env) },
			Settings:  func(ctx context.Context) push.Settings { return pushSettings(ctx, env) },
			Unread: func(ctx context.Context, tenant uint64, record string) bool {
				args := foundation.ServiceArgs{Ctx: ctx, Principal: foundation.ServicePrincipal(tenant)}
				r, _, err := data.Get(args, env.RecordDeps(), notifications.Entity, record)
				if err != nil || r == nil {
					return false
				}
				var read bool
				_ = json.Unmarshal(r["read"], &read)
				return !read
			},
		},
		Publish: func(ctx context.Context, p notifications.Push) error {
			s := js()
			if s == nil {
				return errors.New("there is no JetStream")
			}
			return push.Publish(ctx, s, p)
		},
	}
}

func readPushSection(ctx context.Context, env *Env) push.Section {
	if env == nil || env.Config == nil {
		return push.Section{TTLHours: 12}
	}
	s, _ := config.Read[push.Section](env.Config, deploymentArgs(ctx), push.SectionID)
	return s
}

func pushSettings(ctx context.Context, env *Env) push.Settings {
	s := readPushSection(ctx, env)
	contact := s.Contact
	if contact == "" {
		if m := deploymentMail(ctx, env); m.From != "" {
			contact = "mailto:" + m.From
		} else if h := guestSettings(ctx, env).Hosts; len(h) > 0 {
			contact = "https://" + h[0]
		}
	}
	return push.Settings{Subject: contact, AllowHosts: s.AllowHosts, TTL: time.Duration(s.TTLHours) * time.Hour}
}

var vapid struct {
	sync.Mutex
	raw string
	key *push.Key
}

// vapidKey is the deployment's VAPID key: the webpush section's secret,
// made and stored the first time (as the root tenant's service, at the app
// scope), so every process signs with one key; two making one at once
// settle by the section's revision.
func vapidKey(ctx context.Context, env *Env) (*push.Key, error) {
	vapid.Lock()
	defer vapid.Unlock()
	for try := 0; try < 10; try++ {
		s := readPushSection(ctx, env)
		if s.VAPIDKey != "" {
			if s.VAPIDKey == vapid.raw && vapid.key != nil {
				return vapid.key, nil
			}
			k, err := push.ParseKey(s.VAPIDKey)
			if err != nil {
				return nil, err
			}
			vapid.raw, vapid.key = s.VAPIDKey, k
			return k, nil
		}
		if try > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(200 * time.Millisecond):
			}
			continue
		}
		loc := env.Services()
		if loc == nil {
			return nil, errors.New("no settings service to keep the VAPID key in")
		}
		svc := configproxy.Use(loc, func() configservice.Service { return configimpl.CreateService() })
		args := deploymentArgs(ctx)
		view := svc.Get(configservice.GetArgs{ServiceArgs: args, Section: push.SectionID, Scope: configservice.ScopeApp})
		if view.Common.Code >= 300 {
			return nil, errors.New(view.Common.Message)
		}
		k, err := push.NewKey()
		if err != nil {
			return nil, err
		}
		patch, _ := json.Marshal(map[string]any{"vapidKey": k.Private()})
		res := svc.Set(configservice.SetArgs{ServiceArgs: args, Section: push.SectionID, Scope: configservice.ScopeApp, Patch: patch, Revision: view.Revision})
		if res.Common.Code < 300 {
			pushLog.Info(ctx, "made the deployment's VAPID key")
			vapid.raw, vapid.key = k.Private(), k
			return k, nil
		}
		// another process made one first: read it
	}
	return nil, errors.New("cannot read the deployment's VAPID key")
}
