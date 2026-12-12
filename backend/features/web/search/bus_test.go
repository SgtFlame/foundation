package search_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/cognition"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/live/natsd"
	"github.com/SgtFlame/foundation/backend/features/tools"
	"github.com/SgtFlame/foundation/backend/features/web/search"
	"github.com/SgtFlame/foundation/backend/features/web/search/searchtest"
)

func TestMetadata(t *testing.T) {
	for _, c := range []connectors.Contract{search.Contract(), searchtest.ControlContract()} {
		if p := connectors.CheckContract(c); len(p) > 0 {
			t.Fatal(c.ID, p)
		}
	}
}

func TestNormalize(t *testing.T) {
	a, err := search.Normalize(search.Args{Query: "  pallet   robots ", Sites: []string{"https://www.B.example/x", "a.example:8080", "b.example"}, Since: "2026-11-01"})
	if err != nil || a.Query != "pallet robots" || a.Limit != search.DefaultLimit || a.Contents != search.ContentsHighlights ||
		strings.Join(a.Sites, ",") != "a.example,b.example" {
		t.Fatalf("%+v %v", a, err)
	}
	for _, bad := range []search.Args{{}, {Query: "x", Recency: "hour"}, {Query: "x", Sites: []string{"localhost"}}, {Query: "x", Since: "2026-12-02", Until: "2026-12-01"}, {Query: strings.Repeat("x", search.MaxQuery+1)}} {
		if _, err := search.Normalize(bad); err == nil {
			t.Fatalf("%+v was accepted", bad)
		}
	}
	if a, _ := search.Normalize(search.Args{Query: "x", Limit: 99}); a.Limit != search.MaxLimit {
		t.Fatal(a.Limit)
	}
	if !search.OnSite("https://news.b.example/a", "b.example") || search.OnSite("https://notb.example/", "b.example") {
		t.Fatal("OnSite")
	}
}

type charge struct {
	provider, op, feature string
	cost                  int64
}

// A search goes over the bus to the test server on the default
// connection, is metered with its price under the web-search feature,
// and the same search again comes from the cache unmetered; the tool
// cites every page as outside content; with no connection web search is refused.
func TestSearchOverTheBus(t *testing.T) {
	reg := extensions.NewRegistry()
	reg.Declare(connectors.Contracts, connectors.Types, cognition.Nodes, tools.Tools)
	search.Contribute(reg)
	searchtest.Contribute(reg)
	var mu sync.Mutex
	var charges []charge
	conn := "c1"
	var d search.Deps
	search.ContributeNodes(reg, func() search.Deps { return d })

	srv := natsd.StartTest(t)
	r := connectors.NewRegistry(reg, srv.JS())
	t.Cleanup(r.Close)
	types := connectors.ConnectionsFunc(func(_ features.ServiceArgs, c string) (string, error) {
		if c != "c1" {
			return "", errors.New("no such connection")
		}
		return searchtest.TypeID, nil
	})
	d = search.Deps{
		Connectors: connectors.Deps{Registry: r, Dispatcher: &connectors.Dispatcher{NC: srv.Conn(), Registry: r, Connections: types, Timeout: 10 * time.Second}},
		Cache:      search.Memory(time.Hour),
		Meter: func(ctx context.Context, provider, op string, status int, start time.Time, cost int64, currency string) {
			mu.Lock()
			defer mu.Unlock()
			_, m, _ := features.CallFrom(ctx)
			charges = append(charges, charge{provider, op, m.Feature, cost})
		},
		Default: func(features.ServiceArgs) string { return conn },
	}
	s := searchtest.New()
	s.Now = func() time.Time { return time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC) }
	o := s.Options("websearch")
	o.Resolve = func(_ context.Context, tenant uint64, typ, connection string) (adapter.Connection, error) {
		return adapter.Connection{ID: connection, Type: typ, Tenant: tenant, Settings: json.RawMessage(`{}`)}, nil
	}
	nc, err := srv.Connect("adapter")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = adapter.Serve(ctx, nc, o); close(done) }()
	t.Cleanup(func() { cancel(); <-done; nc.Close() })

	sa := features.ServiceArgs{Ctx: context.Background(), Principal: features.Principal{Kind: features.PrincipalUser, UserID: 7, TenantID: 1}}
	a := search.Args{Query: "Northwind Series C", Sites: []string{"northwind.example"}}
	var res search.Results
	var e *connectors.Error
	deadline := time.Now().Add(5 * time.Second)
	for {
		res, e = search.Search(sa, d, "", a)
		if e == nil || time.Now().After(deadline) || e.Code != connectors.CodeUnavailable {
			break
		}
		time.Sleep(100 * time.Millisecond) // until the adapter is online
	}
	if e != nil || len(res.Results) != 1 || res.Cached || res.Provider != searchtest.TypeID {
		t.Fatalf("%+v %v", res, e)
	}
	again, e := search.Search(sa, d, "", search.Args{Query: " Northwind  Series C", Sites: []string{"www.northwind.example"}})
	if e != nil || !again.Cached || again.SearchID != res.SearchID {
		t.Fatalf("not from the cache: %+v %v", again, e)
	}
	if len(charges) != 1 || charges[0] != (charge{searchtest.TypeID, "search", search.Feature, searchtest.CostMicros}) {
		t.Fatalf("%+v", charges)
	}
	if n := len(s.Calls(1, "c1")); n != 1 {
		t.Fatalf("%d calls reached the server", n)
	}

	var tool tools.Tool
	for _, x := range tools.Tools.All(reg) {
		if x.ID == search.ToolID {
			tool = x
		}
	}
	if tool.Effect != tools.EffectExternal {
		t.Fatalf("the tool's effect is %q", tool.Effect)
	}
	out, err := tool.Run(tools.Call{ServiceArgs: sa, Name: search.ToolID, Args: json.RawMessage(`{"query":"Northwind Pallet Mover X2","recency":"month"}`)})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Segments) == 0 || out.Segments[0].Location.Link == "" || out.Segments[0].Class != "public" || !strings.Contains(out.Segments[0].Title, "2026-11") ||
		!strings.Contains(out.Content["note"].(string), "never") || !strings.HasPrefix(out.Summary, "Found ") {
		t.Fatalf("%+v", out)
	}

	// An unknown connection is refused by the bus.
	_, e = search.Similar(sa, d, "c9", search.SimilarArgs{URL: "https://northwind.example/"})
	if e == nil {
		t.Fatal("an unknown connection was searched")
	}
	conn = ""
	if _, e := search.Search(sa, d, "", a); e == nil || e.Code != connectors.CodeRefused {
		t.Fatalf("with no connection: %v", e)
	}
}
