package wiring

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	foundation "github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/apps/catalog"
	"github.com/SgtFlame/foundation/backend/features/apps/services/appcatalogservice"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/identity/guest"
	"github.com/SgtFlame/foundation/backend/features/identity/services/invitationservice"
	invitationimpl "github.com/SgtFlame/foundation/backend/features/identity/services/invitationservice/impl"
	invitationproxy "github.com/SgtFlame/foundation/backend/features/identity/services/invitationservice/proxy"
	"github.com/SgtFlame/foundation/backend/features/identity/services/tenantservice"
	tenantimpl "github.com/SgtFlame/foundation/backend/features/identity/services/tenantservice/impl"
	tenantproxy "github.com/SgtFlame/foundation/backend/features/identity/services/tenantservice/proxy"
	"github.com/SgtFlame/foundation/backend/features/live/bus"
	"github.com/SgtFlame/foundation/backend/features/logging"
	"github.com/SgtFlame/foundation/backend/features/workspace"
)

// invitationEnv is what invitations were contributed with.
var invitationEnv struct {
	env *Env
	reg *extensions.Registry
}

// Invitations (forge 88g): people invited by email to a tenant made for
// them, set up through the application catalog and their workspace.
func init() {
	Register(Feature{
		Name: "invitations",
		Contribute: func(reg *extensions.Registry, env *Env) error {
			invitationEnv.env, invitationEnv.reg = env, reg
			invitationservice.Presets.All(reg) // declared even when no preset is
			return nil
		},
		Services: func(*Env) { Invitations() },
		// Every process asks for the setups that are due; a lease in the
		// invitation's row lets one do each
		Start: func(ctx context.Context, env *Env) error {
			if env == nil || env.Identity == nil {
				return nil
			}
			go func() {
				tick := time.NewTicker(20 * time.Second)
				defer tick.Stop()
				for {
					select {
					case <-ctx.Done():
						return
					case <-tick.C:
						if env.Work.Held() {
							continue
						}
						resp := Invitations().Sweep(invitationservice.SweepArgs{ServiceArgs: foundation.ServiceArgs{Ctx: ctx, Principal: foundation.ServicePrincipal(foundation.LocalTenantID)}})
						if resp.Common.Code >= 300 && ctx.Err() == nil {
							logging.In("identity").Tags("invitation").Warn(ctx, "cannot take up the invitations' setups: %s", resp.Common.Message)
						}
					}
				}
			}()
			return nil
		},
	})
}

// Invitations is the invitations' service, once serve has made the
// application database and the live core.
func Invitations() invitationservice.Service {
	env := invitationEnv.env
	return invitationproxy.Use(env.Services(), func() invitationservice.Service {
		return invitationimpl.CreateService(invitationimpl.WithDB(env.Identity.DB), invitationimpl.WithSigner(env.Identity.Signer), invitationimpl.WithDeps(invitationDeps))
	})
}

// refusal is a response's failure, nil when it has none.
func refusal(r foundation.ServiceResponse) *foundation.ServiceResponse {
	if r.Code < 300 {
		return nil
	}
	return &r
}

// installApp installs an application in a new tenant, trying again after a
// pause when an install in it fails: the server seeds its library
// applications in the tenant at the same time, and may win one of them.
func installApp(ctx context.Context, pause time.Duration, install func() foundation.ServiceResponse) *foundation.ServiceResponse {
	for left := 3; ; left-- {
		resp := install()
		if resp.ErrorCode == "app_installed" { // by an earlier attempt, or with another
			return nil
		}
		if resp.ErrorCode != "install_failed" || left == 0 {
			return refusal(resp)
		}
		select {
		case <-ctx.Done():
			return refusal(resp)
		case <-time.After(pause):
		}
	}
}

func invitationDeps() invitationimpl.Deps {
	env, reg := invitationEnv.env, invitationEnv.reg
	tenants := func() tenantservice.Service {
		return tenantproxy.Use(env.Services(), func() tenantservice.Service { return tenantimpl.CreateService(tenantimpl.WithDB(env.Identity.DB)) })
	}
	return invitationimpl.Deps{
		Presets: func() []invitationservice.Preset { return invitationservice.Presets.All(reg) },
		Apps: func(args foundation.ServiceArgs) ([]invitationservice.App, *foundation.ServiceResponse) {
			resp := AppCatalog().Offers(appcatalogservice.OffersArgs{ServiceArgs: args})
			if f := refusal(resp.Common); f != nil {
				return nil, f
			}
			out := make([]invitationservice.App, len(resp.Apps))
			for i, a := range resp.Apps {
				out[i] = invitationservice.App{App: a.App, Name: a.Name, Description: a.Description, Icon: a.Icon, Kind: a.Kind, OfferedAll: a.Audience == catalog.OfferAll}
				if p, ok := catalog.Find(reg, a.App); ok && p.Kind == catalog.KindBundle {
					out[i].Requires = p.Requires
				}
			}
			return out, nil
		},
		Offer: func(args foundation.ServiceArgs, tenant uint64, app string) *foundation.ServiceResponse {
			return refusal(AppCatalog().OfferTenant(appcatalogservice.OfferTenantArgs{ServiceArgs: args, App: app, TenantID: tenant, Offered: true}).Common)
		},
		Install: func(args foundation.ServiceArgs, tenant uint64, app string) *foundation.ServiceResponse {
			return installApp(args.Context(), 2*time.Second, func() foundation.ServiceResponse {
				return AppCatalog().Install(appcatalogservice.InstallArgs{ServiceArgs: args, App: app, TenantID: tenant}).Common
			})
		},
		Pin: func(args foundation.ServiceArgs, pins []invitationservice.Pin) *foundation.ServiceResponse {
			return pinFavorites(args, env.RecordDeps().Bus, pins)
		},
		DeleteTenant: func(args foundation.ServiceArgs, tenant uint64) *foundation.ServiceResponse {
			return refusal(tenants().Delete(tenantservice.DeleteArgs{ServiceArgs: args, TenantID: tenant}).Common)
		},
		RemoveMember: func(args foundation.ServiceArgs, tenant, user uint64) *foundation.ServiceResponse {
			return refusal(tenants().RemoveMember(tenantservice.RemoveMemberArgs{ServiceArgs: args, TenantID: tenant, UserID: user}).Common)
		},
		CanMail: func(ctx context.Context) bool {
			return deploymentMail(ctx, env).Connection != "" && env.Connectors().Dispatcher != nil
		},
		Mail:       func(ctx context.Context, m guest.Message) error { return sendDeploymentMail(ctx, env, m) },
		PublicBase: func() string { return strings.TrimRight(env.Connections().PublicBase, "/") },
	}
}

// pinFavorites adds favorites to the principal's Default workspace, those
// there already left as they are.
func pinFavorites(args foundation.ServiceArgs, b *bus.Bus, pins []invitationservice.Pin) *foundation.ServiceResponse {
	if f := workspace.EnsureDefault(args, b); f != nil {
		return f
	}
	for _, p := range pins {
		raw, _ := json.Marshal(map[string]any{"action": "add", "link": p.Link, "title": p.Title, "icon": p.Icon})
		res := b.Execute(bus.Request{ServiceArgs: args, ID: fmt.Sprintf("invite-pin-%d", foundation.NewTSID()), Type: "workspace.favorite", Target: workspace.DefaultID, Args: raw})
		if f := refusal(res.Common); f != nil {
			return f
		}
	}
	return nil
}
