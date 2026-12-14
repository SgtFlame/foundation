package wiring

import (
	"context"
	"errors"
	"os"
	"sync"

	"github.com/nats-io/nats.go/jetstream"

	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/web"
	"github.com/SgtFlame/foundation/backend/features/web/read"
)

// webEnv is the env the web feature was contributed with, read by its
// in-process type when a call comes.
var (
	webEnv  *Env
	webOnce sync.Once
	webDeps web.Deps
)

// Web (forge 63l-1): web.pages@1 and the in-process web.fetch type, which
// reads public pages politely (robots.txt, a turn per site, never a private
// address) and parses them in a child of this program; the Read web page,
// Find site pages and Read feed nodes and the web.read tool.
func init() {
	Register(Feature{
		Name: "web",
		Contribute: func(reg *extensions.Registry, env *Env) error {
			webEnv = env
			web.Contribute(reg)
			web.ContributeNodes(reg, func() connectors.Deps { return env.Connectors() })
			return nil
		},
		Adapter: func(o *adapter.Options) {
			o.Types = append(o.Types, web.Type())
			o.Contracts = append(o.Contracts, web.Contract())
			o.Impls = append(o.Impls, web.Impl(webDepsOf))
		},
	})
}

// webDepsOf is the web feature's fetcher and reader, made once on first
// use; the community feature reads Hacker News through them too.
func webDepsOf() web.Deps {
	webOnce.Do(func() {
		js := func(ctx context.Context, tenant uint64) (jetstream.JetStream, error) {
			if webEnv == nil || webEnv.JetStreamFor == nil {
				return nil, errors.New("no JetStream yet")
			}
			return webEnv.JetStreamFor(ctx, tenant)
		}
		// never parse a stranger's page in the server's own process
		var reader read.Reader = func(context.Context, read.Input) (read.Output, error) {
			return read.Output{}, errors.New("no program to read pages in")
		}
		if webEnv != nil {
			if exe := webEnv.Executable(); exe != "" {
				reader = read.Child(exe)
			}
		}
		webDeps = web.Deps{
			Fetcher: web.NewFetcher(web.KV(js), web.ParseHosts(os.Getenv("FOUNDATION_WEB_ALLOW_HOSTS"))),
			Reader:  reader,
		}
	})
	return webDeps
}
