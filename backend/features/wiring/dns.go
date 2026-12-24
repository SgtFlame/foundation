package wiring

import (
	"context"
	"net"

	"github.com/SgtFlame/foundation/backend/features/azure/arm"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/connectors/connections"
	"github.com/SgtFlame/foundation/backend/features/dns"
	dnsazure "github.com/SgtFlame/foundation/backend/features/dns/azure"
	"github.com/SgtFlame/foundation/backend/features/dns/dnstest"
	"github.com/SgtFlame/foundation/backend/features/domains"
	"github.com/SgtFlame/foundation/backend/features/extensions"
)

// Domains (forge 23k-2): dns.zone@1 with Azure DNS and the DNS test
// server, and the domains whose DNS Axiom looks after, checked by jobs of
// the root tenant.
func init() {
	Register(Feature{
		Name: "dns",
		Contribute: func(reg *extensions.Registry, env *Env) error {
			dns.Contribute(reg)
			connectors.ContributeBuiltins(reg, dnsazure.TypeID, nil, []connectors.Type{dnsazure.Type()})
			dnstest.Contribute(reg, func() connections.Deps { return env.Connections() })
			return domains.Contribute(reg, env.Domains)
		},
		Adapter: func(o *adapter.Options) {
			o.Types = append(o.Types, dnsazure.Type(), dnstest.Type())
			o.Contracts = append(o.Contracts, dns.Contract(), dnstest.ControlContract())
			o.Impls = append(o.Impls, dnsazure.Impl(arm.Options{}), dnstest.Default.Impl())
		},
		Start: func(ctx context.Context, env *Env) error {
			go func() {
				if env.Work.Wait(ctx) { // a restored server's old changes (forge 23d-7d)
					domains.Start(ctx, env.Domains)
				}
			}()
			return nil
		},
	})
}

// Domains is what looking after domains needs.
func (e *Env) Domains() domains.Deps {
	return domains.Deps{Records: e.RecordDeps(), Zones: domains.Bus{Deps: e.Connections()}, Resolver: dnstest.Default.Resolver(net.DefaultResolver)}
}
