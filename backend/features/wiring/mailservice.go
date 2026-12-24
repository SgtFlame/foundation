package wiring

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"

	foundation "github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/azure/arm"
	"github.com/SgtFlame/foundation/backend/features/config"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/connectors/connections"
	"github.com/SgtFlame/foundation/backend/features/domains"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/identity"
	"github.com/SgtFlame/foundation/backend/features/mailhosting"
	mailazure "github.com/SgtFlame/foundation/backend/features/mailhosting/azure"
	"github.com/SgtFlame/foundation/backend/features/mailhosting/hosttest"
	"github.com/SgtFlame/foundation/backend/features/mailservice"
	"github.com/nats-io/nats.go/jetstream"
)

// Mail on Axiom's own servers (forge 23k-3): mail.hosting@1 with Azure and
// the Mail hosting test server, and which tenant may use which domain,
// prepared by jobs of the root tenant.
func init() {
	Register(Feature{
		Name: "mailservice",
		Contribute: func(reg *extensions.Registry, env *Env) error {
			mailhosting.Contribute(reg)
			connectors.ContributeBuiltins(reg, mailazure.TypeID, nil, []connectors.Type{mailazure.Type()})
			hosttest.Contribute(reg, func() connections.Deps { return env.Connections() })
			return mailservice.Contribute(reg, env.MailService)
		},
		Adapter: func(o *adapter.Options) {
			o.Types = append(o.Types, mailazure.Type(), hosttest.Type())
			o.Contracts = append(o.Contracts, mailhosting.Contract(), hosttest.ControlContract())
			o.Impls = append(o.Impls, mailazure.Impl(arm.Options{}), hosttest.Default.Impl())
		},
		Start: func(ctx context.Context, env *Env) error {
			go func() {
				if env.Work.Wait(ctx) { // a restored server's old changes (forge 23d-7d)
					mailservice.Start(ctx, env.MailService)
				}
			}()
			return nil
		},
	})
}

// MailService is what mail on Axiom's servers needs.
func (e *Env) MailService() mailservice.Deps {
	d := mailservice.Deps{Records: e.RecordDeps(), Domains: e.Domains(), Hosting: domains.Bus{Deps: e.Connections(), Contract: mailhosting.ContractRef}}
	if e == nil {
		return d
	}
	d.Settings = func(ctx context.Context) mailservice.Settings {
		if e.Config == nil {
			return mailservice.DefaultSettings
		}
		s, err := config.Read[mailservice.Settings](e.Config, deploymentArgs(ctx), mailservice.SectionID)
		if err != nil {
			return mailservice.DefaultSettings
		}
		return s
	}
	d.OwnDomain = func(ctx context.Context) string {
		_, domain, _ := strings.Cut(deploymentMail(ctx, e).From, "@")
		return strings.ToLower(domain)
	}
	d.Count = func(args foundation.ServiceArgs, op string, n int64) {
		e.Recorder().Amount(args.CallContext(), mailservice.Feature, "axiom", op, n)
	}
	if e.JetStreamFor != nil {
		d.JetStream = func(ctx context.Context) (jetstream.JetStream, error) {
			return e.JetStreamFor(ctx, foundation.RootTenantID)
		}
	}
	if e.Identity == nil {
		return d
	}
	gdb := e.Identity.DB
	d.Tenant = func(ctx context.Context, t uint64) string { return identity.TenantName(ctx, gdb, t) }
	d.Member = func(ctx context.Context, t, u uint64) bool { return identity.IsMember(ctx, gdb, t, u) }
	d.Person = func(ctx context.Context, u uint64) string { return identity.UserName(ctx, gdb, u) }
	d.Tenants = func(ctx context.Context) ([]mailservice.Named, error) {
		l, err := identity.AllTenants(ctx, gdb)
		out := make([]mailservice.Named, 0, len(l))
		for _, t := range l {
			out = append(out, mailservice.Named{ID: strconv.FormatUint(t.ID, 10), Name: t.Name})
		}
		return out, err
	}
	if nc := e.servicesConn(); nc != nil {
		d.TenantsChanged = GrantChanges(nc)
	}
	return d
}

// MailRelay is the deployment's own mail connection (identity.mail) with
// its secrets in place, for the mail.axiom type to send a tenant's mail
// through (forge 23k-3): never for a client, a log or a tool. ok is false
// where there is none.
func (e *Env) MailRelay(ctx context.Context) (typ string, settings json.RawMessage, ok bool, err error) {
	id := deploymentMail(ctx, e).Connection
	d := e.Connections()
	if id == "" || d.Projections == nil {
		return "", nil, false, nil
	}
	c, ok, err := connections.Get(ctx, d.Projections, foundation.RootTenantID, id)
	if err != nil || !ok || connections.Usable(c) != "" {
		return "", nil, false, err
	}
	settings, err = connections.Settings(ctx, d, foundation.RootTenantID, c)
	return c.Type, settings, err == nil, err
}
