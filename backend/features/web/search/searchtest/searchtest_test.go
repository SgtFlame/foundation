package searchtest_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/web/search"
	"github.com/SgtFlame/foundation/backend/features/web/search/contracttest"
	"github.com/SgtFlame/foundation/backend/features/web/search/searchtest"
)

func open(t *testing.T, s *searchtest.Server, settings string) (contracttest.Caller, contracttest.Caller) {
	t.Helper()
	ctx := adapter.Context{Context: context.Background(), Args: features.ServiceArgs{Ctx: context.Background(), Principal: features.Principal{TenantID: 1}}}
	sess, err := s.Impl().Open(ctx, adapter.Connection{ID: "c1", Type: searchtest.TypeID, Tenant: 1, Settings: json.RawMessage(settings)})
	if err != nil {
		t.Fatal(err)
	}
	mk := func(contract string) contracttest.Caller {
		return func(op string, args any) (json.RawMessage, error) {
			raw, _ := json.Marshal(args)
			c := ctx
			c.Contract, c.Operation = contract, op
			return sess.Call(c, op, raw)
		}
	}
	return mk(search.ContractRef), mk(searchtest.ControlRef)
}

func clock() time.Time { return time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC) }

func TestContractSuite(t *testing.T) {
	s := searchtest.New()
	s.Now = clock
	call, _ := open(t, s, `{"index":"a"}`)
	contracttest.Run(t, call, contracttest.Options{Query: "Northwind pallet robots", Site: "northwind.example", Since: "2026-11-01",
		Similar: "https://northwind.example/", Supports: search.ProfileOf(searchtest.TypeID).Supports})
}

func results(t *testing.T, call contracttest.Caller, args map[string]any) search.Results {
	t.Helper()
	raw, err := call("search", args)
	if err != nil {
		t.Fatal(args, err)
	}
	var r search.Results
	_ = json.Unmarshal(raw, &r)
	return r
}

func urls(r search.Results) string {
	var out []string
	for _, x := range r.Results {
		out = append(out, x.URL)
	}
	return strings.Join(out, " ")
}

// The fixtures answer research's questions: the newest launch by
// recency, the round by category, Swedish by lang; siteBase moves
// Northwind's pages; similar finds the competitor.
func TestFixtures(t *testing.T) {
	s := searchtest.New()
	s.Now = clock
	call, _ := open(t, s, `{"siteBase":"http://127.0.0.1:9999/"}`)
	r := results(t, call, map[string]any{"query": "Northwind Pallet Mover X2", "recency": "month", "sites": []string{"127.0.0.1"}})
	if len(r.Results) != 1 || r.Results[0].URL != "http://127.0.0.1:9999/newsroom/2026-11-20-northwind-launches-pallet-mover-x2" || r.SearchID != "st-1" || r.Provider != searchtest.TypeID {
		t.Fatalf("%+v", r)
	}
	r = results(t, call, map[string]any{"query": "Northwind Series C Lakeshore", "category": "news", "excludeSites": []string{"127.0.0.1"}})
	if urls(r) != "https://warehousewire.example/2026/10/03/northwind-robotics-raises-40m" {
		t.Fatalf("%s", urls(r))
	}
	r = results(t, call, map[string]any{"query": "Northwind Pallet Mover X2", "lang": "sv", "contents": "text"})
	if urls(r) != "https://lagerbladet.example/northwind-x2" || !strings.Contains(r.Results[0].Text, "1 500 kg") {
		t.Fatalf("%+v", r)
	}
	r = results(t, call, map[string]any{"query": "Ada Lindqvist CEO", "category": "people"})
	if urls(r) != "https://people.example/ada-lindqvist" || r.Results[0].Highlights[0] == "" {
		t.Fatalf("%+v", r)
	}
	raw, err := call("similar", map[string]any{"url": "http://127.0.0.1:9999/", "limit": 1})
	if err != nil || !strings.Contains(string(raw), "palletpro.example") {
		t.Fatalf("%s %v", raw, err)
	}
}

type state struct {
	Pages  int
	Added  []searchtest.Page
	Seeds  []string
	Calls  []searchtest.Call
	Faults []struct{ Operation string }
	SlowMs int64
}

func read(t *testing.T, ctl contracttest.Caller) state {
	t.Helper()
	raw, err := ctl("state", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	var st state
	_ = json.Unmarshal(raw, &st)
	return st
}

// Seeds answer their query whatever its spacing, added pages are found,
// faults fail the next call, indexes are apart, clear goes back to the
// fixtures.
func TestControl(t *testing.T) {
	s := searchtest.New()
	s.Now = clock
	call, ctl := open(t, s, `{"index":"a"}`)
	other, _ := open(t, s, `{"index":"b"}`)
	if _, err := ctl("seed", map[string]any{"query": "Acme  invoices", "results": []map[string]any{{"url": "https://acme.example/", "title": "Acme", "snippet": "Invoices that chase themselves."}}}); err != nil {
		t.Fatal(err)
	}
	if r := results(t, call, map[string]any{"query": "acme invoices"}); urls(r) != "https://acme.example/" || r.Results[0].Site != "acme.example" {
		t.Fatalf("%+v", r)
	}
	if r := results(t, other, map[string]any{"query": "acme invoices"}); len(r.Results) != 0 {
		t.Fatalf("index b saw a's seed: %+v", r)
	}
	if _, err := ctl("add", map[string]any{"url": "https://brightloop.example/", "title": "Brightloop", "text": "Brightloop sells loop sensors to warehouses.", "category": "company"}); err != nil {
		t.Fatal(err)
	}
	if r := results(t, call, map[string]any{"query": "brightloop sensors"}); urls(r) != "https://brightloop.example/" {
		t.Fatalf("%+v", r)
	}
	if _, err := ctl("add", map[string]any{"url": "nowhere", "title": "x", "text": "y"}); contracttest.Code(err) != connectors.CodeInvalid {
		t.Fatal(err)
	}
	if _, err := ctl("fail", map[string]any{"operation": "search", "kind": "rateLimited", "times": 2}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := call("search", map[string]any{"query": "northwind"}); contracttest.Code(err) != connectors.CodeRateLimited {
			t.Fatal(err)
		}
	}
	results(t, call, map[string]any{"query": "northwind"})
	st := read(t, ctl)
	if st.Pages != 13 || len(st.Added) != 1 || len(st.Seeds) != 1 || st.Seeds[0] != "acme invoices" || len(st.Calls) != 5 || st.Calls[2].Error != "rateLimited" || len(st.Faults) != 0 {
		t.Fatalf("%+v", st)
	}
	if _, err := ctl("clear", map[string]any{}); err != nil {
		t.Fatal(err)
	}
	if st := read(t, ctl); st.Pages != 12 || len(st.Calls) != 0 || len(st.Seeds) != 0 {
		t.Fatalf("%+v", st)
	}
}

// A slow index makes a call wait, and a caller giving up gets unavailable.
func TestSlow(t *testing.T) {
	s := searchtest.New()
	call, ctl := open(t, s, `{}`)
	if _, err := ctl("slow", map[string]any{"ms": 60}); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	results(t, call, map[string]any{"query": "northwind"})
	if time.Since(start) < 60*time.Millisecond {
		t.Fatal("not slowed")
	}
	if read(t, ctl).SlowMs != 60 {
		t.Fatal("slowMs")
	}
}
