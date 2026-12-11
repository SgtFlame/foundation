package wiring

import (
	"context"
	"encoding/json"

	"github.com/SgtFlame/foundation/backend/features/community"
	"github.com/SgtFlame/foundation/backend/features/community/communitytest"
	"github.com/SgtFlame/foundation/backend/features/community/hackernews"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/connectors/connections"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/web/read"
)

// Community (forge 63m-1): community.posts@1, Hacker News as the
// in-process type community.hackernews (read through the web feature's
// guarded fetcher, its HTML texts in the web reader's child process), the
// Community test server with its control call, the Search posts, Recent
// posts and Read thread nodes and the community.search tool.
func init() {
	Register(Feature{
		Name: "community",
		Contribute: func(reg *extensions.Registry, env *Env) error {
			community.Contribute(reg)
			connectors.ContributeBuiltins(reg, hackernews.TypeID, nil, []connectors.Type{hackernews.Type()})
			communitytest.Contribute(reg)
			community.ContributeNodes(reg, func() connectors.Deps { return env.Connectors() })
			communitytest.ContributeLive(reg, func() connections.Deps { return env.Connections() }) // communitytest.call, for forge communitytest
			return nil
		},
		Adapter: func(o *adapter.Options) {
			o.Types = append(o.Types, communitytest.Type(), hackernews.Type())
			o.Contracts = append(o.Contracts, community.Contract(), communitytest.ControlContract())
			o.Impls = append(o.Impls, communitytest.Default.Impl(), hackernews.Impl(hackerNewsOptions))
		},
	})
}

// hackerNewsOptions read HN Search through the web feature's fetcher and
// reader.
func hackerNewsOptions() hackernews.Options {
	d := webDepsOf()
	return hackernews.Options{
		Get: func(ctx context.Context, tenant uint64, u string) ([]byte, *connectors.Error) {
			r, e := d.Fetcher.API(ctx, tenant, u)
			return r.Body, e
		},
		Text: func(ctx context.Context, snippets []string) ([]read.Fragment, error) {
			b, _ := json.Marshal(snippets)
			out, err := d.Reader(ctx, read.Input{Kind: read.KindFragments, URL: "https://news.ycombinator.com/", Body: b})
			return out.Fragments, err
		},
	}
}
