// Package mailhosting is the contract for the services that send mail for
// domains Axiom hosts mail for (forge 23k-3): mail.hosting@1, which Azure
// Communication Services (mailhosting/azure) and the Mail hosting test
// server (mailhosting/hosttest) implement over a Backend. It prepares
// sending (a domain, the records that prove it, the addresses that may
// send); the mail itself goes out over SMTP. Every type passes
// mailhosting/contracttest.
package mailhosting

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"

	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/dns"
	"github.com/SgtFlame/foundation/backend/features/extensions"
)

// The contract's reference.
const (
	ContractID  = "mail.hosting"
	ContractRef = "mail.hosting@1"
)

// The states of a check.
const (
	Unchecked = "unchecked" // not asked for yet
	Checking  = "checking"
	Verified  = "verified"
	Failed    = "failed"
)

// Check is one thing the service looks at before it sends for a domain.
type Check struct {
	ID    string `json:"id"` // domain, spf, dkim, dkim2
	State string `json:"state"`
	Why   string `json:"why,omitempty"`
}

// Domain is a domain at the service.
type Domain struct {
	Name string `json:"name"`
	// Records are those the domain's zone must hold; none while the service
	// is still making the domain.
	Records []dns.Record `json:"records"`
	Checks  []Check      `json:"checks"`
	// Sends is whether the service sends for it now.
	Sends bool `json:"sends"`
}

// Proven is whether every check of the domain is done.
func (d Domain) Proven() bool {
	return len(d.Checks) > 0 && !slices.ContainsFunc(d.Checks, func(c Check) bool { return c.State != Verified })
}

// Backend is one account at a service, as the contract needs it.
type Backend interface {
	Check(ctx context.Context) error
	// Domain answers notFound for one the account does not have.
	Domain(ctx context.Context, name string) (Domain, error)
	Create(ctx context.Context, name string) error
	// Verify starts one check.
	Verify(ctx context.Context, name, check string) error
	// SetSends has the service send for the domain, or no more.
	SetSends(ctx context.Context, name string, on bool) error
	// Senders are the parts before the @ that may send, in lower case.
	Senders(ctx context.Context, name string) ([]string, error)
	PutSender(ctx context.Context, name, local, title string) error
	DeleteSender(ctx context.Context, name, local string) error
}

func code(err error) string {
	var ce *connectors.Error
	if errors.As(err, &ce) {
		return ce.Code
	}
	return ""
}

func bad(format string, a ...any) error {
	return connectors.Errorf(connectors.CodeInvalid, format, a...)
}

// Local is what an address may have before its @: what every service takes.
var Local = regexp.MustCompile(`^[a-z0-9]([a-z0-9._-]{0,62}[a-z0-9])?$`)

// Session serves mail.hosting@1 over a Backend.
type Session struct{ B Backend }

// Close does nothing: backends hold no connection.
func (Session) Close() error { return nil }

// Call runs one operation.
func (s Session) Call(ctx adapter.Context, op string, args json.RawMessage) (json.RawMessage, error) {
	var in struct {
		Domain string `json:"domain"`
		Name   string `json:"name"`
		Title  string `json:"title"`
	}
	if len(args) > 0 {
		if err := json.Unmarshal(args, &in); err != nil {
			return nil, bad("the arguments are not valid: %v", err)
		}
	}
	ok := json.RawMessage(`{"ok":true}`)
	if op == "check" {
		if err := s.B.Check(ctx); err != nil {
			return nil, err
		}
		return ok, nil
	}
	name, err := dns.ZoneName(in.Domain)
	if err != nil {
		return nil, err
	}
	show := func() (json.RawMessage, error) {
		d, err := s.B.Domain(ctx, name)
		if err != nil {
			return nil, err
		}
		if d.Records == nil {
			d.Records = []dns.Record{}
		}
		if d.Checks == nil {
			d.Checks = []Check{}
		}
		return json.Marshal(map[string]any{"domain": d})
	}
	switch op {
	case "domain.get":
		return show()
	case "domain.ensure":
		if _, err := s.B.Domain(ctx, name); code(err) == connectors.CodeNotFound {
			if err := s.B.Create(ctx, name); err != nil && code(err) != connectors.CodeConflict {
				return nil, err
			}
		} else if err != nil {
			return nil, err
		}
		return show()
	case "domain.verify":
		d, err := s.B.Domain(ctx, name)
		if err != nil {
			return nil, err
		}
		for i, c := range d.Checks {
			if c.State == Unchecked || c.State == Failed {
				if err := s.B.Verify(ctx, name, c.ID); err != nil {
					return nil, err
				}
			}
			if i == 0 && c.State != Verified {
				break // whose domain it is comes before the rest
			}
		}
		return show()
	case "domain.send", "domain.stop":
		d, err := s.B.Domain(ctx, name)
		if err != nil {
			return nil, err
		}
		on := op == "domain.send"
		if on && !d.Proven() {
			return nil, connectors.Errorf(connectors.CodeConflict, "%s is not proven yet", name)
		}
		if d.Sends != on {
			if err := s.B.SetSends(ctx, name, on); err != nil {
				return nil, err
			}
		}
		return show()
	case "sender.ensure", "sender.remove":
		if !Local.MatchString(in.Name) {
			return nil, bad("%q is not the part of an address before its @", in.Name)
		}
		have, err := s.B.Senders(ctx, name)
		if err != nil {
			return nil, err
		}
		there := slices.Contains(have, in.Name)
		switch {
		case op == "sender.ensure" && !there:
			err = s.B.PutSender(ctx, name, in.Name, in.Title)
		case op == "sender.remove" && there:
			err = s.B.DeleteSender(ctx, name, in.Name)
		}
		if err != nil {
			return nil, err
		}
		return ok, nil
	}
	return nil, connectors.Errorf(connectors.CodeNotSupported, "no operation %q", op)
}

func obj(props string, required string) json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{` + props + `},"required":[` + required + `]}`)
}

const (
	domainArg  = `"domain":{"type":"string","description":"The domain, such as example.com"}`
	domainProp = `"domain":{"type":"object","description":"The domain at the service","properties":{
  "name":{"type":"string","description":"The domain"},
  "records":{"type":"array","description":"The records its zone must hold; none while the service still makes it","items":{"type":"object","properties":{
    "name":{"type":"string","description":"The name in the zone, or @"},"type":{"type":"string","description":"The record type"},"values":{"type":"array","items":{"type":"string"},"description":"Its values"}},"required":["name","type","values"]}},
  "checks":{"type":"array","description":"What the service looks at, whose domain it is first","items":{"type":"object","properties":{
    "id":{"type":"string","description":"domain, spf, dkim or dkim2"},
    "state":{"type":"string","enum":["unchecked","checking","verified","failed"],"description":"How far it is"},
    "why":{"type":"string","description":"Why it failed"}},"required":["id","state"]}},
  "sends":{"type":"boolean","description":"Whether the service sends for it now"}},"required":["name","records","checks","sends"]}`
	nameArg = `"name":{"type":"string","description":"The part of the address before the @, in lower case"}`
)

// Contract is mail.hosting@1.
func Contract() connectors.Contract {
	errs := []string{connectors.CodeInvalid, connectors.CodeNotFound, connectors.CodeAuth, connectors.CodeConflict, connectors.CodeRateLimited, connectors.CodeUnavailable}
	example := func(state string, sends string) []connectors.Example {
		return []connectors.Example{{Args: json.RawMessage(`{"domain":"example.com"}`),
			Result: json.RawMessage(`{"domain":{"name":"example.com","records":[{"name":"@","type":"TXT","values":["ms-domain-verification=1"]}],"checks":[{"id":"domain","state":"` + state + `"}],"sends":` + sends + `}}`)}}
	}
	domain := func(id, title, description, effect string, ex []connectors.Example) connectors.Operation {
		return connectors.Operation{ID: id, Title: title, Description: description, Effect: effect, Args: obj(domainArg, `"domain"`), Result: obj(domainProp, `"domain"`), Examples: ex, Errors: errs}
	}
	done := obj(`"ok":{"type":"boolean","description":"Always true: a failure is an error"}`, `"ok"`)
	did := json.RawMessage(`{"ok":true}`)
	return connectors.Contract{
		ID: ContractID, Version: 1,
		Meta: connectors.Meta{Title: "Mail hosting", Description: "Prepares a service to send mail for a domain: adds the domain, says which DNS records prove it, checks them, turns sending on and off, and registers the addresses that may send. The mail itself is sent over SMTP. Doing any of it twice changes nothing.", Tags: []string{"infrastructure", "mail", "domain"}},
		Operations: []connectors.Operation{
			domain("domain.ensure", "Add a domain", "The domain at the service, added when it is not there, with the records its zone must hold. The service may need some seconds before it says which.", connectors.EffectWrite, example("unchecked", "false")),
			domain("domain.get", "Get a domain", "The domain at the service: its records, how far each check is, and whether it sends. notFound when the account does not have it.", connectors.EffectRead, example("checking", "false")),
			domain("domain.verify", "Check a domain's records", "Has the service look at the domain's records: whose domain it is first, the others once that is proven. It takes the service minutes; domain.get says how far it is.", connectors.EffectWrite, example("checking", "false")),
			domain("domain.send", "Send for a domain", "Has the service send for a proven domain; conflict when it is not proven.", connectors.EffectWrite, example("verified", "true")),
			domain("domain.stop", "Stop sending for a domain", "Has the service send for the domain no more. The domain and its proof stay, so it can be turned on again.", connectors.EffectWrite, example("verified", "false")),
			{
				ID: "sender.ensure", Title: "Let an address send", Description: "Registers an address of a domain, which services such as Azure need before they send as it.",
				Effect: connectors.EffectWrite, Args: obj(domainArg+","+nameArg+`,"title":{"type":"string","description":"The name shown beside the address"}`, `"domain","name"`), Result: done,
				Examples: []connectors.Example{{Args: json.RawMessage(`{"domain":"example.com","name":"maya","title":"Maya"}`), Result: did}}, Errors: errs,
			},
			{
				ID: "sender.remove", Title: "Let an address send no more", Description: "Removes an address of a domain from those that may send.",
				Effect: connectors.EffectWrite, Args: obj(domainArg+","+nameArg, `"domain","name"`), Result: done,
				Examples: []connectors.Example{{Args: json.RawMessage(`{"domain":"example.com","name":"maya"}`), Result: did}}, Errors: errs,
			},
			{
				ID: "check", Title: "Check", Description: "Signs in and reads the service: whether the connection's credentials work.",
				Effect: connectors.EffectRead, Args: json.RawMessage(`{"type":"object","properties":{}}`), Result: done,
				Examples: []connectors.Example{{Args: json.RawMessage(`{}`), Result: did}}, Errors: []string{connectors.CodeAuth, connectors.CodeUnavailable},
			},
		},
	}
}

// Contribute registers mail.hosting@1.
func Contribute(reg *extensions.Registry) {
	connectors.ContributeBuiltins(reg, "mailhosting", []connectors.Contract{Contract()}, nil)
}
