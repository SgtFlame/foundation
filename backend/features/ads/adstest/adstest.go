// Package adstest is the Ads test server (forge 62j-6): a builtin connector
// type, adstest.ads, implementing ads.reporting@1 over pretend ad accounts
// it keeps in memory, scripted through its own contract adstest.control@1:
// accounts, campaigns, a campaign's spend for a day, and failures, so the
// go-to-market app's ad spend is built and tested without a real network.
// Connections naming the same network share its accounts.
//
// It takes the Social test server's form: a Go builtin with a control
// contract. Its state lives in the process that serves the type: give it
// one adapter instance.
package adstest

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/SgtFlame/foundation/backend/features/ads"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/decimal"
	"github.com/SgtFlame/foundation/backend/features/extensions"
)

// The test server's type and control contract.
const (
	TypeID     = "adstest.ads"
	ControlID  = "adstest.control"
	ControlRef = "adstest.control@1"
)

const settings = `{"type":"object","properties":{
  "network":{"type":"string","title":"Network","description":"The pretend ad network; connections naming the same one share its accounts. The connection's own when left empty"}}}`

// Type is the test server's connector type.
func Type() connectors.Type {
	return connectors.Type{
		ID: TypeID, Contracts: []string{ads.ContractRef, ControlRef}, Source: connectors.SourceBuiltin, Settings: json.RawMessage(settings),
		Meta: connectors.Meta{Title: "Ads test server", Description: "A pretend ad network in memory: implements ads.reporting@1 (ad accounts, campaigns and each campaign's daily spend, impressions, clicks and conversions) and lets tests add accounts and campaigns, set a day's spend or fail calls through adstest.control@1. Connections naming the same network share it. For tests and trying ad spend by hand; it reaches no real network.", Tags: []string{"ads", "advertising", "test"}},
	}
}

// ControlContract is adstest.control@1.
func ControlContract() connectors.Contract {
	ok := json.RawMessage(`{"type":"object","properties":{"ok":{"type":"boolean","description":"Always true"}},"required":["ok"]}`)
	return connectors.Contract{
		ID: ControlID, Version: 1,
		Meta: connectors.Meta{Title: "Ads test server control", Description: "Makes the Ads test server act like an ad network: adds or changes ad accounts and campaigns, sets what a campaign spent on a day, fails calls, and shows its accounts, campaigns, spend and the faults still to happen. For tests only.", Tags: []string{"ads", "advertising", "test"}},
		Operations: []connectors.Operation{
			{
				ID: "account", Title: "Add an account", Description: "Adds an ad account, or changes its name, currency or zone.",
				Effect: connectors.EffectWrite, Args: json.RawMessage(ads.AccountSchema), Result: ok,
				Examples: []connectors.Example{{Args: json.RawMessage(`{"id":"acc-1","name":"Axiom","currency":"usd","zone":"America/Chicago"}`), Result: json.RawMessage(`{"ok":true}`)}},
				Errors:   []string{connectors.CodeInvalid},
			},
			{
				ID: "campaign", Title: "Add a campaign", Description: "Adds a campaign to an account, or changes its name or status (active when left out).",
				Effect: connectors.EffectWrite, Args: json.RawMessage(strings.Replace(ads.CampaignSchema, `"required":["id","name","status","account"]`, `"required":["id","name","account"]`, 1)), Result: ok,
				Examples: []connectors.Example{{Args: json.RawMessage(`{"id":"c-1","name":"launch-week","status":"active","account":"acc-1"}`), Result: json.RawMessage(`{"ok":true}`)}},
				Errors:   []string{connectors.CodeInvalid, connectors.CodeNotFound},
			},
			{
				ID: "spend", Title: "Set a day's spend", Description: "Sets what a campaign spent on a day, with its impressions, clicks and conversions; an amount of 0 with no counts removes the day.",
				Effect: connectors.EffectWrite,
				Args: json.RawMessage(`{"type":"object","properties":{
  "campaign":{"type":"string","description":"The campaign's id"},
  "day":{"type":"string","description":"The day, 2006-01-02"},
  "amount":{"type":"string","description":"What was spent, an exact decimal"},
  "impressions":{"type":"integer","description":"Impressions"},
  "clicks":{"type":"integer","description":"Clicks"},
  "conversions":{"type":"integer","description":"Conversions"}},"required":["campaign","day","amount"]}`),
				Result:   json.RawMessage(ads.DaySchema),
				Examples: []connectors.Example{{Args: json.RawMessage(`{"campaign":"c-1","day":"2026-12-01","amount":"42.50","clicks":87}`), Result: json.RawMessage(`{"day":"2026-12-01","campaign":"c-1","campaignName":"launch-week","amount":"42.50","currency":"usd","clicks":87}`)}},
				Errors:   []string{connectors.CodeInvalid, connectors.CodeNotFound},
			},
			{
				ID: "fail", Title: "Fail the next calls", Description: "Makes the next times calls of an ads.reporting operation fail with the error kind given (rateLimited and unavailable are retried by jobs).",
				Effect: connectors.EffectWrite,
				Args: json.RawMessage(`{"type":"object","properties":{
  "operation":{"type":"string","description":"The ads.reporting operation, e.g. spend.daily"},
  "times":{"type":"integer","minimum":1,"description":"How many calls fail; once when left out"},
  "kind":{"type":"string","enum":["auth","notFound","conflict","invalid","rateLimited","unavailable","notSupported"],"description":"The error code; unavailable when left out"}},"required":["operation"]}`),
				Result: ok, Examples: []connectors.Example{{Args: json.RawMessage(`{"operation":"spend.daily","times":2,"kind":"rateLimited"}`), Result: json.RawMessage(`{"ok":true}`)}},
				Errors: []string{connectors.CodeInvalid},
			},
			{
				ID: "state", Title: "Show the state", Description: "The network's accounts, campaigns and campaign-days of spend, and the faults still to happen.",
				Effect: connectors.EffectRead, Args: json.RawMessage(`{"type":"object","properties":{}}`),
				Result: json.RawMessage(`{"type":"object","properties":{
  "accounts":{"type":"array","items":` + ads.AccountSchema + `,"description":"The accounts"},
  "campaigns":{"type":"array","items":` + ads.CampaignSchema + `,"description":"The campaigns"},
  "days":{"type":"array","items":` + ads.DaySchema + `,"description":"Campaign-days of spend, oldest first"},
  "faults":{"type":"array","description":"Faults still to happen","items":{"type":"object","properties":{"operation":{"type":"string","description":"The operation"},"times":{"type":"integer","description":"Calls left to fail"},"kind":{"type":"string","description":"The error code"}},"required":["operation"]}}},"required":["accounts","campaigns","days","faults"]}`),
				Examples: []connectors.Example{{Args: json.RawMessage(`{}`), Result: json.RawMessage(`{"accounts":[],"campaigns":[],"days":[],"faults":[]}`)}},
			},
		},
	}
}

// Contribute registers the test server's type and control contract.
func Contribute(reg *extensions.Registry) {
	connectors.ContributeBuiltins(reg, TypeID, []connectors.Contract{ControlContract()}, []connectors.Type{Type()})
}

// Server holds every network in this process.
type Server struct {
	mu       sync.Mutex
	networks map[string]*network
}

// New makes an empty test server.
func New() *Server { return &Server{networks: map[string]*network{}} }

// Default is the test server the builtin adapter serves.
var Default = New()

type fault struct {
	kind  string
	times int
}

type network struct {
	accounts  map[string]*ads.Account
	campaigns map[string]*ads.Campaign
	days      map[string]*ads.Day // by campaign/day
	faults    map[string]*fault
}

func (s *Server) network(tenant uint64, name string) *network {
	k := fmt.Sprintf("%d/%s", tenant, name)
	n := s.networks[k]
	if n == nil {
		n = &network{accounts: map[string]*ads.Account{}, campaigns: map[string]*ads.Campaign{}, days: map[string]*ads.Day{}, faults: map[string]*fault{}}
		s.networks[k] = n
	}
	return n
}

// Impl is the adapter implementation of the test server's type.
func (s *Server) Impl() adapter.Impl {
	return adapter.Impl{Type: TypeID, Open: func(ctx adapter.Context, conn adapter.Connection) (adapter.Session, error) {
		var st struct{ Network string }
		_ = json.Unmarshal(conn.Settings, &st)
		if st.Network == "" {
			st.Network = conn.ID
		}
		return &session{s: s, tenant: ctx.Tenant(), network: st.Network}, nil
	}}
}

// Options are adapter options serving only the test server, for tests.
func (s *Server) Options(name string) adapter.Options {
	return adapter.Options{Name: name, Types: []connectors.Type{Type()}, Contracts: []connectors.Contract{ads.Contract(), ControlContract()}, Impls: []adapter.Impl{s.Impl()}}
}

type session struct {
	s       *Server
	tenant  uint64
	network string
}

func (x *session) Close() error { return nil }

func errf(code, format string, args ...any) error { return connectors.Errorf(code, format, args...) }

func sorted[T any](m map[string]*T, less func(a, b *T) bool) []T {
	out := make([]*T, 0, len(m))
	for _, v := range m {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return less(out[i], out[j]) })
	vals := make([]T, len(out))
	for i, v := range out {
		vals[i] = *v
	}
	return vals
}

func dayLess(a, b *ads.Day) bool {
	if a.Day != b.Day {
		return a.Day < b.Day
	}
	return a.Campaign < b.Campaign
}

func (x *session) Call(ctx adapter.Context, op string, args json.RawMessage) (json.RawMessage, error) {
	x.s.mu.Lock()
	defer x.s.mu.Unlock()
	n := x.s.network(x.tenant, x.network)
	if ctx.Contract == ControlRef {
		return x.control(n, op, args)
	}
	if f := n.faults[op]; f != nil && f.times > 0 {
		f.times--
		if f.times == 0 {
			delete(n.faults, op)
		}
		return nil, errf(f.kind, "the test server failed %s as asked", op)
	}
	switch op {
	case "check":
		return json.RawMessage(`{"ok":true}`), nil
	case "accounts.list":
		return json.Marshal(map[string]any{"accounts": sorted(n.accounts, func(a, b *ads.Account) bool { return a.ID < b.ID })})
	case "campaigns.list":
		var in struct{ Account string }
		_ = json.Unmarshal(args, &in)
		if in.Account == "" {
			return nil, errf(connectors.CodeInvalid, "campaigns.list needs an account")
		}
		if n.accounts[in.Account] == nil {
			return nil, errf(connectors.CodeNotFound, "there is no ad account %q", in.Account)
		}
		out := []ads.Campaign{}
		for _, c := range sorted(n.campaigns, func(a, b *ads.Campaign) bool { return a.ID < b.ID }) {
			if c.Account == in.Account {
				out = append(out, c)
			}
		}
		return json.Marshal(map[string]any{"campaigns": out})
	case "spend.daily":
		account, days, err := ads.Range(args)
		if err != nil {
			return nil, err
		}
		if n.accounts[account] == nil {
			return nil, errf(connectors.CodeNotFound, "there is no ad account %q", account)
		}
		want := map[string]bool{}
		for _, d := range days {
			want[d] = true
		}
		out := ads.Spend{Account: account, Days: []ads.Day{}}
		for _, d := range sorted(n.days, dayLess) {
			if c := n.campaigns[d.Campaign]; c != nil && c.Account == account && want[d.Day] {
				d.CampaignName = c.Name
				out.Days = append(out.Days, d)
			}
		}
		return json.Marshal(out)
	}
	return nil, errf(connectors.CodeNotSupported, "the test server has no operation %s", op)
}

func (x *session) control(n *network, op string, args json.RawMessage) (json.RawMessage, error) {
	ok := json.RawMessage(`{"ok":true}`)
	switch op {
	case "account":
		var a ads.Account
		if err := json.Unmarshal(args, &a); err != nil || a.ID == "" || a.Name == "" || a.Currency == "" {
			return nil, errf(connectors.CodeInvalid, "an account needs an id, a name and a currency")
		}
		if a.Zone != "" {
			if _, err := time.LoadLocation(a.Zone); err != nil {
				return nil, errf(connectors.CodeInvalid, "zone %q is not an IANA time zone", a.Zone)
			}
		}
		n.accounts[a.ID] = &a
		return ok, nil
	case "campaign":
		var c ads.Campaign
		if err := json.Unmarshal(args, &c); err != nil || c.ID == "" || c.Name == "" || c.Account == "" {
			return nil, errf(connectors.CodeInvalid, "a campaign needs an id, a name and an account")
		}
		if n.accounts[c.Account] == nil {
			return nil, errf(connectors.CodeNotFound, "there is no ad account %q", c.Account)
		}
		if c.Status == "" {
			c.Status = "active"
		}
		n.campaigns[c.ID] = &c
		return ok, nil
	case "spend":
		var d ads.Day
		if err := json.Unmarshal(args, &d); err != nil {
			return nil, errf(connectors.CodeInvalid, "the arguments cannot be read: %v", err)
		}
		c := n.campaigns[d.Campaign]
		if c == nil {
			return nil, errf(connectors.CodeNotFound, "there is no campaign %q", d.Campaign)
		}
		if _, err := time.Parse(time.DateOnly, d.Day); err != nil {
			return nil, errf(connectors.CodeInvalid, "day is a day like 2026-12-01")
		}
		amt, err := decimal.Parse(d.Amount)
		if err != nil || amt.Sign() < 0 {
			return nil, errf(connectors.CodeInvalid, "amount %q is not a decimal of 0 or more", d.Amount)
		}
		k := d.Campaign + "/" + d.Day
		if amt.Sign() == 0 && d.Impressions == nil && d.Clicks == nil && d.Conversions == nil {
			delete(n.days, k)
			return json.Marshal(d)
		}
		d.Currency = n.accounts[c.Account].Currency
		d.CampaignName = c.Name
		n.days[k] = &d
		return json.Marshal(d)
	case "fail":
		var in struct {
			Operation, Kind string
			Times           int
		}
		_ = json.Unmarshal(args, &in)
		if in.Operation == "" {
			return nil, errf(connectors.CodeInvalid, "fail needs an operation")
		}
		if in.Kind == "" {
			in.Kind = connectors.CodeUnavailable
		}
		n.faults[in.Operation] = &fault{kind: in.Kind, times: max(in.Times, 1)}
		return ok, nil
	case "state":
		type f struct {
			Operation string `json:"operation"`
			Times     int    `json:"times"`
			Kind      string `json:"kind"`
		}
		faults := []f{}
		for op, ft := range n.faults {
			faults = append(faults, f{Operation: op, Times: ft.times, Kind: ft.kind})
		}
		sort.Slice(faults, func(i, j int) bool { return faults[i].Operation < faults[j].Operation })
		return json.Marshal(map[string]any{
			"accounts":  sorted(n.accounts, func(a, b *ads.Account) bool { return a.ID < b.ID }),
			"campaigns": sorted(n.campaigns, func(a, b *ads.Campaign) bool { return a.ID < b.ID }),
			"days":      sorted(n.days, dayLess),
			"faults":    faults,
		})
	}
	return nil, errf(connectors.CodeNotSupported, "the test server's control has no operation %s", op)
}
