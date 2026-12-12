package wiring

import (
	"context"
	"encoding/json"
	"errors"

	foundation "github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/identity"
	"github.com/SgtFlame/foundation/backend/features/identity/guest"
	"github.com/SgtFlame/foundation/backend/features/nexus/invites"
)

// Nexus invites (forge 68c-1): the Invite code and Mail an invite nodes the
// Nexus app's invite graphs use, over the services account's JetStream
// (codes unique in the deployment), the application database (is the
// address a member's?) and the mail senders: the tenant's invite
// connection, or the deployment's sender.
func init() {
	Register(Feature{
		Name: "nexusinvites",
		Contribute: func(reg *extensions.Registry, env *Env) error {
			invites.Contribute(reg, func() invites.Deps { return inviteDeps(env) })
			return nil
		},
	})
}

func inviteDeps(env *Env) invites.Deps {
	if env == nil || env.Identity == nil {
		return invites.Deps{}
	}
	id := env.Identity
	return invites.Deps{
		JetStream: id.JetStream(),
		Member: func(ctx context.Context, tenant uint64, email string) (uint64, bool) {
			return identity.MemberByEmail(ctx, id.DB, tenant, email)
		},
		TenantName: func(ctx context.Context, tenant uint64) string { return identity.TenantName(ctx, id.DB, tenant) },
		UserName:   func(ctx context.Context, user uint64) string { return identity.UserName(ctx, id.DB, user) },
		Hosts:      func(ctx context.Context) []string { return guestSettings(ctx, env).Hosts },
		Send: func(ctx context.Context, tenant uint64, connection string, m invites.Mail) error {
			if connection == "" {
				return sendDeploymentMail(ctx, env, guest.Message{To: m.To, Subject: m.Subject, Body: m.Body})
			}
			return sendTenantMail(ctx, env, tenant, connection, m)
		},
	}
}

// sendTenantMail sends m through one of the tenant's mail.transport@1
// connections, as the tenant's service principal (the connection is the
// one the tenant's administrators set in the Nexus app's settings).
func sendTenantMail(ctx context.Context, env *Env, tenant uint64, connection string, m invites.Mail) error {
	d := env.Connectors().Dispatcher
	if d == nil {
		return errors.New("no connector dispatcher")
	}
	raw, _ := json.Marshal(map[string]any{"message": map[string]any{"to": []map[string]any{{"address": m.To}}, "subject": m.Subject, "format": "text", "body": m.Body}})
	args := foundation.ServiceArgs{Ctx: ctx, Principal: foundation.ServicePrincipal(tenant)}
	args.Meta = args.Meta.WithFeature("nexus-invite-mail")
	if _, e := d.Call(args, connectors.Call{Contract: "mail.transport@1", Operation: "send", Connection: connection, Args: raw}); e != nil {
		return errors.Join(errors.New("the tenant's invite sender failed"), e)
	}
	return nil
}
