package wiring

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/SgtFlame/foundation/backend/features/mailservice"
	"net/http"
	"time"

	foundation "github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/config"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/identity"
	"github.com/SgtFlame/foundation/backend/features/identity/guest"
	"github.com/SgtFlame/foundation/backend/features/identity/guest/home"
	"github.com/SgtFlame/foundation/backend/features/live"
	"github.com/SgtFlame/foundation/backend/features/live/rest/livehandlers"
	"github.com/SgtFlame/foundation/backend/features/live/services/liveservice"
	liveimpl "github.com/SgtFlame/foundation/backend/features/live/services/liveservice/impl"
	liveproxy "github.com/SgtFlame/foundation/backend/features/live/services/liveservice/proxy"
	"github.com/SgtFlame/foundation/backend/features/logging"
	"github.com/SgtFlame/foundation/backend/features/notifications"
	"github.com/gin-gonic/gin"
	"github.com/nats-io/nats.go/jetstream"
	"gorm.io/gorm"
)

// Identity is what guests' sign-in needs from the server (forge 68b-1):
// the application database, the token signer and the services account's
// JetStream, set by serve once they are made.
type Identity struct {
	DB        *gorm.DB
	Signer    *identity.Signer
	JetStream func() jetstream.JetStream
}

// Guests (forge 68b-1): the identity.mail and identity.guest sections, the
// guest hosts that member sign-in refuses, and the guest routes under
// /api/v1/guest, whose codes go out through the deployment's mail sender,
// a mail.transport@1 connection in the root tenant, over the connector bus.
func init() {
	Register(Feature{
		Name: "guests",
		Contribute: func(reg *extensions.Registry, env *Env) error {
			guest.Contribute(reg)
			live.Calls.Register(reg, mailTestCall(func(ctx context.Context, m guest.Message) error {
				if env == nil {
					return guest.ErrNoSender
				}
				return sendDeploymentMail(ctx, env, m)
			}))
			// one live view of a guest's tenants (forge 68d-2)
			home.Contribute(reg, func() home.Deps {
				if env == nil || env.Identity == nil {
					return home.Deps{Tenants: func(context.Context, uint64) ([]identity.GuestTenant, error) { return nil, nil }}
				}
				return home.Deps{Subscriptions: env.Subscriptions, Tenants: func(ctx context.Context, user uint64) ([]identity.GuestTenant, error) {
					return identity.GuestTenants(ctx, env.Identity.DB, user)
				}}
			})
			return nil
		},
		// The mention digest (forge 68d-2: hourly, daily or weekly): every process sweeps every
		// quarter hour; the day's key lets one send each guest's.
		Start: func(ctx context.Context, env *Env) error {
			if env == nil || env.Identity == nil {
				return nil
			}
			go func() {
				tick := time.NewTicker(15 * time.Minute)
				defer tick.Stop()
				for {
					select {
					case <-ctx.Done():
						return
					case <-tick.C:
						if env.Work.Held() {
							continue
						}
						if _, err := guest.SendDigests(ctx, digestDeps(env)); err != nil {
							guestLog.Warn(ctx, "sending guests' mention digests: %v", err)
						}
					}
				}
			}()
			return nil
		},
		Routes: func(router gin.IRouter, env *Env) {
			if env == nil || env.Identity == nil {
				return
			}
			identity.SetGuestHosts(func(ctx context.Context) []string { return guestSettings(ctx, env).Hosts })
			guest.Register(router, func() guest.Deps { return guestDeps(env) })
			// A guest's one live connection across their tenants (forge 68d-1)
			router.GET(guest.Path+"live", livehandlers.Guest(func() liveservice.Service {
				return liveproxy.Use(env.Services(), func() liveservice.Service { return liveimpl.CreateService() })
			}, func(r *http.Request) (foundation.Principal, error) { return guest.Authenticate(r, env.Identity.Signer) }, guestTenants{env.Identity.DB}))
		},
	})
}

// guestTenants tells the live connection where a user is a guest.
type guestTenants struct{ db *gorm.DB }

func (g guestTenants) Guest(ctx context.Context, user, tenant uint64) bool {
	return identity.IsGuest(ctx, g.db, tenant, user)
}

// guestDeps are the guest sign-in's deps (forge 68c-2: the join pages
// share them).
func guestDeps(env *Env) guest.Deps {
	return guest.Deps{DB: env.Identity.DB, Signer: env.Identity.Signer, JetStream: env.Identity.JetStream(),
		Send: func(ctx context.Context, m guest.Message) error { return sendDeploymentMail(ctx, env, m) },
		Configured: func(ctx context.Context) bool {
			return deploymentMail(ctx, env).Connection != "" && env.Connectors().Dispatcher != nil
		},
		Brand: func(ctx context.Context) guest.Brand { return guestSettings(ctx, env).Brand },
	}
}

// deploymentArgs are the root tenant's service principal's, which holds
// the deployment's mail connection.
func deploymentArgs(ctx context.Context) foundation.ServiceArgs {
	return foundation.ServiceArgs{Ctx: ctx, Principal: foundation.ServicePrincipal(foundation.RootTenantID)}
}

func deploymentMail(ctx context.Context, env *Env) guest.Mail {
	if env.Config == nil {
		return guest.Mail{}
	}
	m, _ := config.Read[guest.Mail](env.Config, deploymentArgs(ctx), guest.MailSectionID)
	return m
}

func guestSettings(ctx context.Context, env *Env) guest.Hosts {
	if env.Config == nil {
		return guest.Hosts{}
	}
	h, _ := config.Read[guest.Hosts](env.Config, deploymentArgs(ctx), guest.GuestSectionID)
	return h
}

// sendDeploymentMail sends m through the deployment's mail sender, as the
// root tenant's service principal.
func sendDeploymentMail(ctx context.Context, env *Env, m guest.Message) error {
	st := deploymentMail(ctx, env)
	d := env.Connectors().Dispatcher
	if st.Connection == "" || d == nil {
		return guest.ErrNoSender
	}
	msg := map[string]any{"to": []map[string]any{{"address": m.To}}, "subject": m.Subject, "format": "text", "body": m.Body}
	if m.ID != "" {
		msg["messageId"] = m.ID
	}
	if st.From != "" {
		from := map[string]any{"address": st.From}
		if st.FromName != "" {
			from["name"] = st.FromName
		}
		msg["from"] = from
	}
	if st.ReplyTo != "" {
		msg["replyTo"] = []map[string]any{{"address": st.ReplyTo}}
	}
	raw, _ := json.Marshal(map[string]any{"message": msg})
	args := deploymentArgs(ctx)
	args.Meta = args.Meta.WithFeature("identity-guest-mail")
	if _, e := d.Call(args, connectors.Call{Contract: "mail.transport@1", Operation: "send", Connection: st.Connection, Args: raw}); e != nil {
		return errors.Join(errors.New("the deployment's mail sender failed"), e)
	}
	// It took its place in the hour everybody shares (forge 23k-3)
	if err := mailservice.CountOwn(ctx, env.MailService()); err != nil {
		guestLog.Warn(ctx, "a message of the deployment's own was not counted: %v", err)
	}
	return nil
}

var guestLog = logging.In("guest").Tags("digest")

// digestDeps are the mention digest's deps (forge 68d-2): a guest's unread
// notifications in each tenant, read as the guest there.
func digestDeps(env *Env) guest.DigestDeps {
	return guest.DigestDeps{Deps: guestDeps(env),
		Host: func(ctx context.Context) string {
			if hosts := guestSettings(ctx, env).Hosts; len(hosts) > 0 {
				return hosts[0]
			}
			return ""
		},
		Unseen: func(ctx context.Context, user, tenant uint64, since time.Time) ([]guest.Unseen, error) {
			args := foundation.ServiceArgs{Ctx: ctx, Principal: foundation.Principal{Kind: foundation.PrincipalUser, UserID: user, TenantID: tenant, Guest: true}}
			list, err := notifications.UnreadSince(args, env.RecordDeps(), since)
			out := make([]guest.Unseen, 0, len(list))
			for _, n := range list {
				out = append(out, guest.Unseen{Title: n.Title, Body: n.Body, Link: n.Link, At: n.At})
			}
			return out, err
		}}
}
