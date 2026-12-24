// Package contracttest is the suite every mail.hosting@1 type passes
// (forge 23k-3): Azure against its simulator and the Mail hosting test
// server here.
package contracttest

import (
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/mailhosting"
)

// Caller calls one mail.hosting operation of the type under test.
type Caller func(op string, args any) (json.RawMessage, error)

// Options say what the suite may change.
type Options struct {
	// Domain is one the account does not have yet.
	Domain string
	// Senders are the addresses registered now, the parts before the @.
	Senders func() []string
}

// Code is a connector error's code.
func Code(err error) string {
	var ce *connectors.Error
	if errors.As(err, &ce) {
		return ce.Code
	}
	return ""
}

// Run runs the suite: check signs in; a domain is added once and says its
// records; it is not sent for before it is proven; its checks end verified,
// whose domain it is first; sending goes on and off, twice each; addresses
// are registered and removed, twice each.
func Run(t *testing.T, call Caller, o Options) {
	t.Helper()
	dom := func(op string) mailhosting.Domain {
		t.Helper()
		raw, err := call(op, map[string]string{"domain": o.Domain})
		if err != nil {
			t.Fatalf("%s: %v", op, err)
		}
		var r struct{ Domain mailhosting.Domain }
		if err := json.Unmarshal(raw, &r); err != nil || r.Domain.Name != o.Domain {
			t.Fatalf("%s: %s %v", op, raw, err)
		}
		return r.Domain
	}
	if _, err := call("check", map[string]any{}); err != nil {
		t.Fatal("check:", err)
	}
	if _, err := call("domain.get", map[string]string{"domain": o.Domain}); Code(err) != connectors.CodeNotFound {
		t.Fatalf("domain.get of none: %v", err)
	}
	if _, err := call("domain.ensure", map[string]string{"domain": "no domain"}); Code(err) != connectors.CodeInvalid {
		t.Fatalf("domain.ensure of no domain: %v", err)
	}
	var d mailhosting.Domain
	for range 5 {
		if d = dom("domain.ensure"); len(d.Records) > 0 {
			break
		}
	}
	if len(d.Records) < 2 || len(d.Checks) < 2 || d.Checks[0].ID != "domain" || d.Sends || d.Proven() {
		t.Fatalf("a new domain: %+v", d)
	}
	if _, err := call("domain.send", map[string]string{"domain": o.Domain}); Code(err) != connectors.CodeConflict {
		t.Fatalf("sending before it is proven: %v", err)
	}
	for range 10 {
		dom("domain.verify")
		if d = dom("domain.get"); d.Proven() {
			break
		}
	}
	if !d.Proven() {
		t.Fatalf("its checks never end: %+v", d.Checks)
	}
	for _, on := range []bool{true, true, false, false, true} {
		op := "domain.stop"
		if on {
			op = "domain.send"
		}
		if d = dom(op); d.Sends != on {
			t.Fatalf("%s: %+v", op, d)
		}
	}
	if _, err := call("sender.ensure", map[string]string{"domain": o.Domain, "name": "a@b"}); Code(err) != connectors.CodeInvalid {
		t.Fatalf("a sender that is none: %v", err)
	}
	for _, op := range []string{"sender.ensure", "sender.ensure", "sender.remove", "sender.remove"} {
		if _, err := call(op, map[string]string{"domain": o.Domain, "name": "maya", "title": "Maya"}); err != nil {
			t.Fatalf("%s: %v", op, err)
		}
		if got := slices.Contains(o.Senders(), "maya"); got != (op == "sender.ensure") {
			t.Fatalf("after %s: %v", op, o.Senders())
		}
	}
}
