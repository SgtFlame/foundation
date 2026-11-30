package toolsnodes

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/live"
	"github.com/SgtFlame/foundation/backend/features/tools"
)

type listFeed struct {
	ctx    context.Context
	params json.RawMessage
	got    chan any
}

func (f listFeed) Args() features.ServiceArgs {
	return features.ServiceArgs{Ctx: f.ctx, Principal: features.LocalPrincipal()}
}
func (f listFeed) Context() context.Context             { return f.ctx }
func (f listFeed) Params() json.RawMessage              { return f.params }
func (f listFeed) Store() live.Store                    { return nil }
func (f listFeed) Snapshot(data any, _ live.Position)   { f.got <- data }
func (f listFeed) Change(d live.Delta, _ live.Position) { f.got <- d.Value }

// tools.list gives the server tools by name, narrowed by search, and
// leaves out client tools (forge 26j-2).
func TestToolsListQuery(t *testing.T) {
	reg := extensions.NewRegistry()
	tools.Tools.Register(reg, tools.Tool{Descriptor: extensions.Descriptor{ID: "zeta.find"}, Title: "Find zeta", Description: "Finds zetas", Effect: tools.EffectRead})
	tools.Tools.Register(reg, tools.Tool{Descriptor: extensions.Descriptor{ID: "alpha.make"}, Title: "Make alpha", Description: "Makes an alpha", Effect: tools.EffectWrite})
	tools.Tools.Register(reg, tools.Tool{Descriptor: extensions.Descriptor{ID: "ui.pick"}, Title: "Pick", Description: "Asks the user", Location: tools.LocationClient})
	contributeListQuery(reg)
	var q live.Query
	for _, x := range live.Queries.All(reg) {
		if x.ID == ListQuery {
			q = x
		}
	}
	run := func(params string) string {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		f := listFeed{ctx: ctx, params: json.RawMessage(params), got: make(chan any, 1)}
		go func() { _ = q.Run(f) }()
		b, _ := json.Marshal(<-f.got)
		return string(b)
	}
	if got := run(`{}`); !strings.Contains(got, `"id":"alpha.make"`) || strings.Index(got, "alpha.make") > strings.Index(got, "zeta.find") || strings.Contains(got, "ui.pick") {
		t.Fatalf("all: %s", got)
	}
	if got := run(`{"search":"zeta"}`); strings.Contains(got, "alpha") || !strings.Contains(got, "zeta.find") {
		t.Fatalf("search: %s", got)
	}
}
