// Package dnstest is the DNS test server (forge 23k-2): a builtin
// connector type, dnstest.zones, implementing dns.zone@1 over zones in
// memory, scripted through its own contract dnstest.control@1 (records
// made by hand, a domain's registrar pointed here or away, calls failing),
// so domains are built and tested without a provider or a real domain.
// Connections naming the same account share its zones.
//
// Its state lives in the process that serves the type: give it one adapter
// instance.
package dnstest

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/connectors/connections"
	"github.com/SgtFlame/foundation/backend/features/dns"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/live"
	"github.com/SgtFlame/foundation/backend/features/logging"
)

// The test server's type, control contract and live call.
const (
	TypeID     = "dnstest.zones"
	ControlID  = "dnstest.control"
	ControlRef = "dnstest.control@1"
	CallID     = "dnstest.call"
)

var log = logging.In("dns").Tags("dnstest")

// NameServers are the servers every zone here is given.
var NameServers = []string{"ns1.dns.test", "ns2.dns.test"}

const settings = `{"type":"object","properties":{
  "account":{"type":"string","title":"Account","description":"The pretend account; connections naming the same one share its zones. The connection's own when left empty"}}}`

// Type is the test server's connector type.
func Type() connectors.Type {
	return connectors.Type{
		ID: TypeID, Contracts: []string{dns.ContractRef, ControlRef}, Source: connectors.SourceBuiltin, Settings: json.RawMessage(settings),
		Meta: connectors.Meta{Title: "DNS test server", Description: "Pretend DNS zones in memory: implements dns.zone@1, and lets tests make records by hand, point a domain's registrar here or away, or fail calls through dnstest.control@1. For tests and trying domains by hand; no real domain is touched.", Tags: []string{"infrastructure", "dns", "test"}},
	}
}

// ControlContract is dnstest.control@1.
func ControlContract() connectors.Contract {
	ok := json.RawMessage(`{"type":"object","properties":{"ok":{"type":"boolean","description":"Always true"}},"required":["ok"]}`)
	did := json.RawMessage(`{"ok":true}`)
	zone := `"zone":{"type":"string","description":"The domain"}`
	return connectors.Contract{
		ID: ControlID, Version: 1,
		Meta: connectors.Meta{Title: "DNS test server control", Description: "Makes the DNS test server act like the world around a real one: somebody changing records by hand, a registrar naming its servers, calls failing. For tests only.", Tags: []string{"infrastructure", "dns", "test"}},
		Operations: []connectors.Operation{
			{
				ID: "put", Title: "Make a record by hand", Description: "Writes a record set as somebody would in the provider's own pages, whoever's it was; no values removes it.",
				Effect: connectors.EffectWrite, Args: json.RawMessage(`{"type":"object","properties":{` + zone + `,"name":{"type":"string","description":"The name in the zone, or @"},"type":{"type":"string","description":"The record type"},"values":{"type":"array","items":{"type":"string"},"description":"Its values"}},"required":["zone","name","type"]}`), Result: ok,
				Examples: []connectors.Example{{Args: json.RawMessage(`{"zone":"example.test","name":"@","type":"MX","values":["10 mail.example.net"]}`), Result: did}},
				Errors:   []string{connectors.CodeInvalid, connectors.CodeNotFound},
			},
			{
				ID: "delegate", Title: "Point a domain", Description: "Sets the name servers the domain's registrar names, as the world sees them: this server's own when none are given.",
				Effect: connectors.EffectWrite, Args: json.RawMessage(`{"type":"object","properties":{` + zone + `,"nameServers":{"type":"array","items":{"type":"string"},"description":"The name servers"}},"required":["zone"]}`), Result: ok,
				Examples: []connectors.Example{{Args: json.RawMessage(`{"zone":"example.test"}`), Result: did}},
			},
			{
				ID: "fail", Title: "Fail the next calls", Description: "Makes the next times calls of a dns.zone operation fail with the error kind given.",
				Effect: connectors.EffectWrite, Args: json.RawMessage(`{"type":"object","properties":{
  "operation":{"type":"string","description":"The dns.zone operation, e.g. records.apply"},
  "times":{"type":"integer","minimum":1,"description":"How many calls fail; once when left out"},
  "kind":{"type":"string","enum":["auth","notFound","conflict","invalid","rateLimited","unavailable","notSupported"],"description":"The error code; unavailable when left out"}},"required":["operation"]}`),
				Result: ok, Examples: []connectors.Example{{Args: json.RawMessage(`{"operation":"records.apply","kind":"auth"}`), Result: did}},
				Errors: []string{connectors.CodeInvalid},
			},
		},
	}
}

// Contribute registers the test server's type and control contract, and
// dnstest.call, for `forge dnstest`: one operation on a test server
// connection, ending with one result event.
func Contribute(reg *extensions.Registry, deps func() connections.Deps) {
	connectors.ContributeBuiltins(reg, TypeID, []connectors.Contract{ControlContract()}, []connectors.Type{Type()})
	live.Calls.Register(reg, live.Call{
		Descriptor: extensions.Descriptor{ID: CallID, Source: TypeID}, Title: "Drive the DNS test server",
		Description: "Runs one operation on a DNS test server connection: {connection, control, operation, args}, control choosing dnstest.control@1 (put, delegate, fail) over dns.zone@1. Ends with one result event, the operation's result.",
		Run: func(c live.CallRun) *features.ServiceResponse {
			var a struct {
				Connection string          `json:"connection"`
				Control    bool            `json:"control"`
				Operation  string          `json:"operation"`
				Args       json.RawMessage `json:"args"`
			}
			if err := json.Unmarshal(c.Args, &a); err != nil || a.Connection == "" || a.Operation == "" {
				return c.Fail(http.StatusBadRequest, log.Code("invalid_args").Errorf("dnstest.call needs a connection and an operation"))
			}
			d := deps()
			conn, ok, err := connections.Get(c.Context(), d.Projections, c.Principal.TenantID, a.Connection)
			switch {
			case err != nil:
				return c.Fail(http.StatusInternalServerError, err)
			case !ok || conn.Type != TypeID:
				return c.Fail(http.StatusNotFound, log.Code("connection_not_found").Errorf("there is no DNS test server connection %s", a.Connection))
			}
			if err := d.CheckUse(c.ServiceArgs, conn); err != nil {
				return c.Fail(http.StatusForbidden, err)
			}
			contract := dns.ContractRef
			if a.Control {
				contract = ControlRef
			}
			if len(a.Args) == 0 {
				a.Args = json.RawMessage(`{}`)
			}
			out, e := d.Dispatcher.Call(c.ServiceArgs, connectors.Call{Contract: contract, Operation: a.Operation, Connection: a.Connection, Args: a.Args})
			if e != nil {
				return c.Fail(http.StatusBadGateway, log.Code(e.Code).Errorf("%s", e.Message))
			}
			c.Emit("result", out)
			return nil
		},
	})
}

// Server holds every account in this process, and what the world sees of
// its domains.
type Server struct {
	mu       sync.Mutex
	accounts map[string]*account
	seen     map[string][]string // domain → the name servers its registrar names
}

// New makes an empty test server.
func New() *Server { return &Server{accounts: map[string]*account{}, seen: map[string][]string{}} }

// Default is the test server the builtin adapter serves.
var Default = New()

type fault struct {
	kind  string
	times int
}

type account struct {
	s      *Server
	n      int
	zones  map[string]map[string]dns.Record // domain → "NAME TYPE" → its set
	faults map[string]*fault
}

// Impl is the server's adapter implementation.
func (s *Server) Impl() adapter.Impl {
	return adapter.Impl{Type: TypeID, Open: func(ctx adapter.Context, conn adapter.Connection) (adapter.Session, error) {
		var st struct{ Account string }
		_ = json.Unmarshal(conn.Settings, &st)
		if st.Account == "" {
			st.Account = conn.ID
		}
		return &session{a: s.account(fmt.Sprintf("%d/%s", ctx.Tenant(), st.Account))}, nil
	}}
}

func (s *Server) account(key string) *account {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.accounts[key]
	if a == nil {
		a = &account{s: s, zones: map[string]map[string]dns.Record{}, faults: map[string]*fault{}}
		s.accounts[key] = a
	}
	return a
}

type session struct{ a *account }

func (x *session) Close() error { return nil }

func (x *session) Call(ctx adapter.Context, op string, args json.RawMessage) (json.RawMessage, error) {
	if ctx.Contract == ControlRef {
		return x.a.control(op, args)
	}
	x.a.s.mu.Lock()
	f := x.a.faults[op]
	if f != nil {
		if f.times--; f.times == 0 {
			delete(x.a.faults, op)
		}
	}
	x.a.s.mu.Unlock()
	if f != nil {
		return nil, connectors.Errorf(f.kind, "the test server failed %s as asked", op)
	}
	return dns.Session{B: x.a}.Call(ctx, op, args)
}

func (a *account) control(op string, args json.RawMessage) (json.RawMessage, error) {
	var in struct {
		dns.Record
		Zone        string   `json:"zone"`
		NameServers []string `json:"nameServers"`
		Operation   string   `json:"operation"`
		Kind        string   `json:"kind"`
		Times       int      `json:"times"`
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return nil, connectors.Errorf(connectors.CodeInvalid, "the arguments cannot be read: %v", err)
	}
	a.s.mu.Lock()
	defer a.s.mu.Unlock()
	switch op {
	case "put":
		z := a.zones[in.Zone]
		if z == nil {
			return nil, connectors.Errorf(connectors.CodeNotFound, "there is no zone %s", in.Zone)
		}
		if len(in.Values) == 0 {
			delete(z, in.Name+" "+strings.ToUpper(in.Type))
			break
		}
		in.Owner = ""
		if in.TTL == 0 {
			in.TTL = dns.DefaultTTL
		}
		r, err := dns.Normalize(in.Record)
		if err != nil {
			return nil, err
		}
		a.write(z, r)
	case "delegate":
		if len(in.NameServers) == 0 {
			in.NameServers = NameServers
		}
		a.s.seen[in.Zone] = in.NameServers
	case "fail":
		if in.Kind == "" {
			in.Kind = connectors.CodeUnavailable
		}
		a.faults[in.Operation] = &fault{kind: in.Kind, times: max(in.Times, 1)}
	default:
		return nil, connectors.Errorf(connectors.CodeNotSupported, "no operation %q", op)
	}
	return json.RawMessage(`{"ok":true}`), nil
}

func (a *account) write(z map[string]dns.Record, r dns.Record) {
	a.n++
	r.Revision = fmt.Sprint(a.n)
	z[r.Name+" "+r.Type] = r
}

// The account as dns.Backend.

func (a *account) Check(context.Context) error { return nil }

func zone(name string) dns.Zone {
	return dns.Zone{ID: "test-" + name, Name: name, NameServers: slices.Clone(NameServers)}
}

func (a *account) Zones(context.Context) ([]dns.Zone, error) {
	a.s.mu.Lock()
	defer a.s.mu.Unlock()
	var out []dns.Zone
	for n := range a.zones {
		out = append(out, zone(n))
	}
	slices.SortFunc(out, func(x, y dns.Zone) int { return strings.Compare(x.Name, y.Name) })
	return out, nil
}

func (a *account) Zone(_ context.Context, name string) (dns.Zone, error) {
	a.s.mu.Lock()
	defer a.s.mu.Unlock()
	if a.zones[name] == nil {
		return dns.Zone{}, connectors.Errorf(connectors.CodeNotFound, "there is no zone %s", name)
	}
	return zone(name), nil
}

func (a *account) Create(_ context.Context, name string) (dns.Zone, error) {
	a.s.mu.Lock()
	defer a.s.mu.Unlock()
	if a.zones[name] != nil {
		return dns.Zone{}, connectors.Errorf(connectors.CodeConflict, "there is a zone %s", name)
	}
	a.zones[name] = map[string]dns.Record{}
	a.write(a.zones[name], dns.Record{Name: dns.Apex, Type: "NS", TTL: 172800, Values: slices.Clone(NameServers)})
	return zone(name), nil
}

func (a *account) Records(_ context.Context, z dns.Zone) ([]dns.Record, error) {
	a.s.mu.Lock()
	defer a.s.mu.Unlock()
	out := []dns.Record{}
	for _, r := range a.zones[z.Name] {
		r.Values = slices.Clone(r.Values)
		out = append(out, r)
	}
	slices.SortFunc(out, func(x, y dns.Record) int { return strings.Compare(x.Name+" "+x.Type, y.Name+" "+y.Type) })
	return out, nil
}

func (a *account) Put(_ context.Context, z dns.Zone, r dns.Record) error {
	a.s.mu.Lock()
	defer a.s.mu.Unlock()
	if a.zones[z.Name][r.Name+" "+r.Type].Revision != r.Revision {
		return connectors.Errorf(connectors.CodeConflict, "%s %s changed meanwhile", r.Type, r.Name)
	}
	a.write(a.zones[z.Name], r)
	return nil
}

func (a *account) Delete(_ context.Context, z dns.Zone, r dns.Record) error {
	a.s.mu.Lock()
	defer a.s.mu.Unlock()
	if a.zones[z.Name][r.Name+" "+r.Type].Revision != r.Revision {
		return connectors.Errorf(connectors.CodeConflict, "%s %s changed meanwhile", r.Type, r.Name)
	}
	delete(a.zones[z.Name], r.Name+" "+r.Type)
	return nil
}

// NSResolver looks up the name servers the world sees of a domain.
type NSResolver interface {
	LookupNS(ctx context.Context, name string) ([]*net.NS, error)
}

// Resolver answers for the domains the server was told how the world sees
// (delegate) and for every .test domain, which no real server has
// (RFC 2606), and asks next for the others.
func (s *Server) Resolver(next NSResolver) NSResolver { return resolver{s: s, next: next} }

type resolver struct {
	s    *Server
	next NSResolver
}

func (r resolver) LookupNS(ctx context.Context, name string) ([]*net.NS, error) {
	n := strings.TrimSuffix(strings.ToLower(name), ".")
	r.s.mu.Lock()
	seen, ok := r.s.seen[n]
	r.s.mu.Unlock()
	if !ok && !strings.HasSuffix(n, ".test") {
		return r.next.LookupNS(ctx, name)
	}
	if len(seen) == 0 {
		return nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
	}
	out := []*net.NS{}
	for _, h := range seen {
		out = append(out, &net.NS{Host: h + "."})
	}
	return out, nil
}
