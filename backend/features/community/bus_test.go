package community_test

import (
	"context"
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/cognition"
	"github.com/SgtFlame/foundation/backend/features/community"
	"github.com/SgtFlame/foundation/backend/features/community/hackernews"
	"github.com/SgtFlame/foundation/backend/features/community/hackernews/hnsim"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/live/natsd"
	"github.com/SgtFlame/foundation/backend/features/tools"
	"github.com/SgtFlame/foundation/backend/features/web"
	"github.com/SgtFlame/foundation/backend/features/web/read"
)

func TestMain(m *testing.M) {
	if read.ChildRequested() {
		read.ServeChild()
		return
	}
	os.Exit(m.Run())
}

func TestMetadata(t *testing.T) {
	if p := connectors.CheckContract(community.Contract()); len(p) > 0 {
		t.Fatal(p)
	}
}

// The tool reaches community.hackernews over the connector bus with no
// connection, its texts read in a child of this program, and cites every
// post; the nodes' failures carry the connector's code.
func TestToolOverTheBus(t *testing.T) {
	reg := extensions.NewRegistry()
	reg.Declare(connectors.Contracts, connectors.Types, cognition.Nodes, tools.Tools)
	community.Contribute(reg)
	connectors.ContributeBuiltins(reg, hackernews.TypeID, nil, []connectors.Type{hackernews.Type()})
	var cx connectors.Deps
	community.ContributeNodes(reg, func() connectors.Deps { return cx })

	srv := natsd.StartTest(t)
	r := connectors.NewRegistry(reg, srv.JS())
	t.Cleanup(r.Close)
	cx = connectors.Deps{Registry: r, Dispatcher: &connectors.Dispatcher{NC: srv.Conn(), Registry: r, Timeout: 10 * time.Second}}

	sim := hnsim.New()
	t.Cleanup(sim.Close)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	f := web.NewFetcher(web.Memory(), web.ParseHosts(sim.Host()))
	f.Gap = time.Millisecond
	reader := read.Child(exe)
	o := hackernews.Options{Base: sim.URL(),
		Get: func(ctx context.Context, tenant uint64, u string) ([]byte, *connectors.Error) {
			res, e := f.API(ctx, tenant, u)
			return res.Body, e
		},
		Text: func(ctx context.Context, snippets []string) ([]read.Fragment, error) {
			b, _ := json.Marshal(snippets)
			out, err := reader(ctx, read.Input{Kind: read.KindFragments, URL: "https://news.ycombinator.com/", Body: b})
			return out.Fragments, err
		}}
	nc, err := srv.Connect("adapter")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		_ = adapter.Serve(ctx, nc, adapter.Options{Name: "community", Types: []connectors.Type{hackernews.Type()}, Contracts: []connectors.Contract{community.Contract()},
			Impls: []adapter.Impl{hackernews.Impl(func() hackernews.Options { return o })}})
		close(done)
	}()
	t.Cleanup(func() { cancel(); <-done; nc.Close() })

	var tool tools.Tool
	for _, x := range tools.Tools.All(reg) {
		if x.ID == community.ToolID {
			tool = x
		}
	}
	if tool.Effect != tools.EffectRead {
		t.Fatalf("the tool's effect is %q", tool.Effect)
	}
	sa := features.ServiceArgs{Ctx: context.Background(), Principal: features.Principal{Kind: features.PrincipalUser, UserID: 7, TenantID: 1}}
	call := tools.Call{ServiceArgs: sa, Name: community.ToolID, Args: json.RawMessage(`{"query":"invoices","kinds":["launch","ask"],"since":"2026-12-01"}`)}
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
	posts := res.Content["posts"].([]map[string]any)
	if len(posts) != 2 || len(res.Segments) != 2 || res.Segments[1].Location.Link != hackernews.ItemURL+strconv.FormatInt(hnsim.LaunchID, 10) ||
		!strings.Contains(res.Segments[1].Text, "I'm Jane, CTO of Acme") || !strings.Contains(res.Segments[1].Title, "janedoe on Hacker News, 2026-12-10") {
		t.Fatalf("%+v", res)
	}
	// a thread through the bus
	var th community.ThreadResult
	if e := community.Call(sa, cx, "", "thread", community.ThreadArgs{ID: strconv.FormatInt(hnsim.HiringID, 10)}, &th); e != nil || len(th.Replies) != 3 || th.Replies[0].Link != "https://brightloop.example/jobs" {
		t.Fatalf("thread: %v %+v", e, th)
	}
	if e := community.Call(sa, cx, "", "thread", community.ThreadArgs{ID: "1"}, &th); e == nil || e.Code != connectors.CodeNotFound {
		t.Fatalf("a missing thread: %v", e)
	}
}
