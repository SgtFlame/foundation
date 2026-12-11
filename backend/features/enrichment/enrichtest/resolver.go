package enrichtest

import (
	"context"
	"net"
	"strings"

	"github.com/SgtFlame/foundation/backend/features/enrichment"
)

// Resolver gives the Enrichment test server's seeded domains (forge
// 62k-4: northwind.test, bluefern.test, catchall.test) mail servers, so
// Verify email treats its people's addresses as a real deployment treats a
// real company's, and asks next (the system's resolver) for every other
// domain. .test never resolves in DNS (RFC 2606), so no real domain changes.
func Resolver(next enrichment.MXResolver) enrichment.MXResolver {
	return seeded{next: next}
}

type seeded struct{ next enrichment.MXResolver }

func (s seeded) LookupMX(ctx context.Context, name string) ([]*net.MX, error) {
	domain := strings.ToLower(strings.TrimSuffix(name, "."))
	cs, _ := Seed()
	for _, c := range cs {
		if c.Domain == domain {
			return []*net.MX{{Host: "mx." + domain + ".", Pref: 10}}, nil
		}
	}
	return s.next.LookupMX(ctx, name)
}
