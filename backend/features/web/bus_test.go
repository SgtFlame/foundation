package web_test

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/cognition"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/live/natsd"
	"github.com/SgtFlame/foundation/backend/features/tools"
	"github.com/SgtFlame/foundation/backend/features/web"
	"github.com/SgtFlame/foundation/backend/features/web/read"
	"github.com/SgtFlame/foundation/backend/features/web/webtest"
	"github.com/nats-io/nats.go/jetstream"
)

// The contract and type pass the connector checks.
func TestMetadata(t *testing.T) {
	if p := connectors.CheckContract(web.Contract()); len(p) > 0 {
		t.Fatalf("contract: %v", p)
	}
	if p := connectors.CheckType(web.Type(), func(ref string) (connectors.Contract, bool) { return web.Contract(), ref == web.PagesRef }); len(p) > 0 {
		t.Fatalf("type: %v", p)
	}
}

// The tool reaches web.fetch over the connector bus, read in a child of
// this program, cached in the tenant's KV bucket, and cites the page.
func TestToolOverTheBus(t *testing.T) {
	reg := extensions.NewRegistry()
	reg.Declare(connectors.Contracts, connectors.Types, cognition.Nodes, tools.Tools)
	web.Contribute(reg)
	var cx connectors.Deps
	web.ContributeNodes(reg, func() connectors.Deps { return cx })

	srv := natsd.StartTest(t)
	r := connectors.NewRegistry(reg, srv.JS())
	t.Cleanup(r.Close)
	cx = connectors.Deps{Registry: r, Dispatcher: &connectors.Dispatcher{NC: srv.Conn(), Registry: r, Timeout: 10 * time.Second}}

	site, ts := webtest.Start(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	f := web.NewFetcher(web.KV(func(context.Context, uint64) (jetstream.JetStream, error) { return srv.JS(), nil }), web.ParseHosts(strings.TrimPrefix(ts.URL, "http://")))
	f.Gap = 5 * time.Millisecond
	deps := web.Deps{Fetcher: f, Reader: read.Child(exe)}
	nc, err := srv.Connect("adapter")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		_ = adapter.Serve(ctx, nc, adapter.Options{Name: "web", Types: []connectors.Type{web.Type()}, Contracts: []connectors.Contract{web.Contract()},
			Impls: []adapter.Impl{web.Impl(func() web.Deps { return deps })}})
		close(done)
	}()
	t.Cleanup(func() { cancel(); <-done; nc.Close() })

	var tool tools.Tool
	for _, x := range tools.Tools.All(reg) {
		if x.ID == web.ToolID {
			tool = x
		}
	}
	if tool.Effect != tools.EffectExternal {
		t.Fatalf("the tool's effect is %q", tool.Effect)
	}
	sa := features.ServiceArgs{Ctx: context.Background(), Principal: features.Principal{Kind: features.PrincipalUser, UserID: 7, TenantID: 1}}
	call := tools.Call{ServiceArgs: sa, Name: web.ToolID, Args: json.RawMessage(`{"url":"` + ts.URL + `/about"}`)}
	var res tools.Result
	deadline := time.Now().Add(5 * time.Second)
	for {
		res, err = tool.Run(call)
		if err == nil || time.Now().After(deadline) || !strings.Contains(err.Error(), "unavailable") {
			break
		}
		time.Sleep(100 * time.Millisecond) // until the adapter is online
	}
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Content["text"].(string), "Founded in 2014") || len(res.Segments) != 1 || res.Segments[0].Location.Link != ts.URL+"/about" {
		t.Fatalf("%+v", res)
	}
	// read again: from the bucket
	if _, err := tool.Run(call); err != nil || site.Hits("/about") != 1 {
		t.Fatalf("%v, /about fetched %d times", err, site.Hits("/about"))
	}
	// a refusal reaches the model as text
	call.Args = json.RawMessage(`{"url":"http://169.254.169.254/latest/meta-data/"}`)
	if _, err := tool.Run(call); err == nil || !strings.Contains(err.Error(), "refused") {
		t.Fatalf("metadata address: %v", err)
	}
	// discover and feed through the bus
	var d web.DiscoverResult
	if e := web.Call(sa, cx, "discover", web.DiscoverArgs{Site: ts.URL, Limit: 5}, &d); e != nil || len(d.Pages) == 0 {
		t.Fatalf("discover: %v %+v", e, d)
	}
	var fr web.FeedResult
	if e := web.Call(sa, cx, "feed", map[string]string{"url": ts.URL + "/feed.xml"}, &fr); e != nil || len(fr.Entries) != len(webtest.Releases) {
		t.Fatalf("feed: %v %+v", e, fr)
	}
}
