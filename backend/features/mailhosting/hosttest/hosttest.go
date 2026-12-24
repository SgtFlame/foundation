// Package hosttest is the Mail hosting test server (forge 23k-3): a
// builtin connector type, hosttest.mail, implementing mail.hosting@1 over
// domains in memory, scripted through its own contract hosttest.control@1
// (checks that fail, calls that fail, what it holds), so the mail service
// is built and tested without a provider. Connections naming the same
// account share its domains.
//
// Its state lives in the process that serves the type: give it one adapter
// instance.
package hosttest

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"sync"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/connectors/connections"
	"github.com/SgtFlame/foundation/backend/features/dns"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/live"
	"github.com/SgtFlame/foundation/backend/features/logging"
	"github.com/SgtFlame/foundation/backend/features/mailhosting"
)

// The test server's type, control contract and live call.
const (
	TypeID     = "hosttest.mail"
	ControlID  = "hosttest.control"
	ControlRef = "hosttest.control@1"
	CallID     = "hosttest.call"
)

var log = logging.In("mail").Tags("hosttest")

const settings = `{"type":"object","properties":{
  "account":{"type":"string","title":"Account","description":"The pretend account; connections naming the same one share its domains. The connection's own when left empty"}}}`

// Type is the test server's connector type.
func Type() connectors.Type {
	return connectors.Type{
		ID: TypeID, Contracts: []string{mailhosting.ContractRef, ControlRef}, Source: connectors.SourceBuiltin, Settings: json.RawMessage(settings),
		Meta: connectors.Meta{Title: "Mail hosting test server", Description: "Pretends to prepare domains for sending mail: implements mail.hosting@1 in memory, and lets tests make checks or calls fail through hosttest.control@1. For tests and trying the mail service by hand; no mail is sent and no real domain is touched.", Tags: []string{"infrastructure", "mail", "test"}},
	}
}

// ControlContract is hosttest.control@1.
func ControlContract() connectors.Contract {
	ok := json.RawMessage(`{"type":"object","properties":{"ok":{"type":"boolean","description":"Always true"}},"required":["ok"]}`)
	did := json.RawMessage(`{"ok":true}`)
	return connectors.Contract{
		ID: ControlID, Version: 1,
		Meta: connectors.Meta{Title: "Mail hosting test server control", Description: "Makes the Mail hosting test server act like the world around a real one: a domain's check failing, calls failing. For tests only.", Tags: []string{"infrastructure", "mail", "test"}},
		Operations: []connectors.Operation{
			{
				ID: "refuse", Title: "Fail a check", Description: "Has one check of every domain fail when it is asked for next, until it is let pass again.",
				Effect: connectors.EffectWrite, Args: json.RawMessage(`{"type":"object","properties":{"check":{"type":"string","enum":["domain","spf","dkim","dkim2"],"description":"The check"},"pass":{"type":"boolean","description":"Let it pass again"}},"required":["check"]}`), Result: ok,
				Examples: []connectors.Example{{Args: json.RawMessage(`{"check":"spf"}`), Result: did}},
			},
			{
				ID: "fail", Title: "Fail the next calls", Description: "Makes the next times calls of a mail.hosting operation fail with the error kind given.",
				Effect: connectors.EffectWrite, Args: json.RawMessage(`{"type":"object","properties":{
  "operation":{"type":"string","description":"The mail.hosting operation, e.g. sender.ensure"},
  "times":{"type":"integer","minimum":1,"description":"How many calls fail; once when left out"},
  "kind":{"type":"string","enum":["auth","notFound","conflict","invalid","rateLimited","unavailable","notSupported"],"description":"The error code; unavailable when left out"}},"required":["operation"]}`),
				Result: ok, Examples: []connectors.Example{{Args: json.RawMessage(`{"operation":"sender.ensure","kind":"auth"}`), Result: did}},
			},
			{
				ID: "show", Title: "Show what it holds", Description: "The addresses registered for a domain, and whether it is sent for.",
				Effect: connectors.EffectRead, Args: json.RawMessage(`{"type":"object","properties":{"domain":{"type":"string","description":"The domain"}},"required":["domain"]}`),
				Result:   json.RawMessage(`{"type":"object","properties":{"senders":{"type":"array","items":{"type":"string"},"description":"The parts before the @"},"sends":{"type":"boolean","description":"Whether it is sent for"}},"required":["senders","sends"]}`),
				Examples: []connectors.Example{{Args: json.RawMessage(`{"domain":"example.test"}`), Result: json.RawMessage(`{"senders":["maya"],"sends":true}`)}},
			},
		},
	}
}

// Contribute registers the test server's type and control contract, and
// hosttest.call, one operation on a test server connection ending with one
// result event.
func Contribute(reg *extensions.Registry, deps func() connections.Deps) {
	connectors.ContributeBuiltins(reg, TypeID, []connectors.Contract{ControlContract()}, []connectors.Type{Type()})
	live.Calls.Register(reg, live.Call{
		Descriptor: extensions.Descriptor{ID: CallID, Source: TypeID}, Title: "Drive the Mail hosting test server",
		Description: "Runs one operation on a Mail hosting test server connection: {connection, control, operation, args}, control choosing hosttest.control@1 (refuse, fail, show) over mail.hosting@1. Ends with one result event, the operation's result.",
		Run: func(c live.CallRun) *features.ServiceResponse {
			var a struct {
				Connection string          `json:"connection"`
				Control    bool            `json:"control"`
				Operation  string          `json:"operation"`
				Args       json.RawMessage `json:"args"`
			}
			if err := json.Unmarshal(c.Args, &a); err != nil || a.Connection == "" || a.Operation == "" {
				return c.Fail(http.StatusBadRequest, log.Code("invalid_args").Errorf("hosttest.call needs a connection and an operation"))
			}
			d := deps()
			conn, ok, err := connections.Get(c.Context(), d.Projections, c.Principal.TenantID, a.Connection)
			switch {
			case err != nil:
				return c.Fail(http.StatusInternalServerError, err)
			case !ok || conn.Type != TypeID:
				return c.Fail(http.StatusNotFound, log.Code("connection_not_found").Errorf("there is no Mail hosting test server connection %s", a.Connection))
			}
			if err := d.CheckUse(c.ServiceArgs, conn); err != nil {
				return c.Fail(http.StatusForbidden, err)
			}
			contract := mailhosting.ContractRef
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

// Server holds every account in this process.
type Server struct {
	mu       sync.Mutex
	accounts map[string]*account
}

// New makes an empty test server.
func New() *Server { return &Server{accounts: map[string]*account{}} }

// Default is the test server the builtin adapter serves.
var Default = New()

type fault struct {
	kind  string
	times int
}

type domain struct {
	checks  []mailhosting.Check
	sends   bool
	senders []string
}

type account struct {
	s       *Server
	domains map[string]*domain
	refuse  map[string]bool
	faults  map[string]*fault
}

// Impl is the server's adapter implementation.
func (s *Server) Impl() adapter.Impl {
	return adapter.Impl{Type: TypeID, Open: func(ctx adapter.Context, conn adapter.Connection) (adapter.Session, error) {
		var st struct{ Account string }
		_ = json.Unmarshal(conn.Settings, &st)
		if st.Account == "" {
			st.Account = conn.ID
		}
		key := fmt.Sprintf("%d/%s", ctx.Tenant(), st.Account)
		s.mu.Lock()
		defer s.mu.Unlock()
		a := s.accounts[key]
		if a == nil {
			a = &account{s: s, domains: map[string]*domain{}, refuse: map[string]bool{}, faults: map[string]*fault{}}
			s.accounts[key] = a
		}
		return &session{a: a}, nil
	}}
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
	return mailhosting.Session{B: x.a}.Call(ctx, op, args)
}

func (a *account) control(op string, args json.RawMessage) (json.RawMessage, error) {
	var in struct {
		Check, Operation, Kind, Domain string
		Pass                           bool
		Times                          int
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return nil, connectors.Errorf(connectors.CodeInvalid, "the arguments cannot be read: %v", err)
	}
	a.s.mu.Lock()
	defer a.s.mu.Unlock()
	switch op {
	case "refuse":
		a.refuse[in.Check] = !in.Pass
	case "fail":
		if in.Kind == "" {
			in.Kind = connectors.CodeUnavailable
		}
		a.faults[in.Operation] = &fault{kind: in.Kind, times: max(in.Times, 1)}
	case "show":
		d := a.domains[in.Domain]
		if d == nil {
			d = &domain{}
		}
		return json.Marshal(map[string]any{"senders": append([]string{}, d.senders...), "sends": d.sends})
	default:
		return nil, connectors.Errorf(connectors.CodeNotSupported, "no operation %q", op)
	}
	return json.RawMessage(`{"ok":true}`), nil
}

// The account as mailhosting.Backend.

func (a *account) Check(context.Context) error { return nil }

// with runs do on a domain there is.
func (a *account) with(name string, do func(*domain) error) error {
	a.s.mu.Lock()
	defer a.s.mu.Unlock()
	d := a.domains[name]
	if d == nil {
		return connectors.Errorf(connectors.CodeNotFound, "there is no domain %s", name)
	}
	return do(d)
}

func (a *account) Domain(_ context.Context, name string) (out mailhosting.Domain, err error) {
	err = a.with(name, func(d *domain) error {
		out = mailhosting.Domain{Name: name, Checks: slices.Clone(d.checks), Sends: d.sends, Records: []dns.Record{
			{Name: dns.Apex, Type: "TXT", Values: []string{"hosttest-verification=" + name}},
			{Name: dns.Apex, Type: "TXT", Values: []string{"v=spf1 include:spf.mail.test -all"}},
			{Name: "s1._domainkey", Type: "CNAME", Values: []string{"s1._domainkey.mail.test"}},
			{Name: "s2._domainkey", Type: "CNAME", Values: []string{"s2._domainkey.mail.test"}},
		}}
		return nil
	})
	return out, err
}

func (a *account) Create(_ context.Context, name string) error {
	a.s.mu.Lock()
	defer a.s.mu.Unlock()
	d := &domain{}
	for _, id := range []string{"domain", "spf", "dkim", "dkim2"} {
		d.checks = append(d.checks, mailhosting.Check{ID: id, State: mailhosting.Unchecked})
	}
	a.domains[name] = d
	return nil
}

func (a *account) Verify(_ context.Context, name, check string) error {
	return a.with(name, func(d *domain) error {
		for i := range d.checks {
			if c := &d.checks[i]; c.ID == check {
				c.State, c.Why = mailhosting.Verified, ""
				if a.refuse[check] {
					c.State, c.Why = mailhosting.Failed, "the record was not found"
				}
			}
		}
		return nil
	})
}

func (a *account) SetSends(_ context.Context, name string, on bool) error {
	return a.with(name, func(d *domain) error { d.sends = on; return nil })
}

func (a *account) Senders(_ context.Context, name string) (out []string, err error) {
	err = a.with(name, func(d *domain) error { out = slices.Clone(d.senders); return nil })
	return out, err
}

func (a *account) PutSender(_ context.Context, name, local, _ string) error {
	return a.with(name, func(d *domain) error { d.senders = append(d.senders, local); return nil })
}

func (a *account) DeleteSender(_ context.Context, name, local string) error {
	return a.with(name, func(d *domain) error {
		d.senders = slices.DeleteFunc(d.senders, func(s string) bool { return s == local })
		return nil
	})
}
