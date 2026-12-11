// Package contracttest is the suite every crm.enrichment@1 type passes
// (forge 62k-1): the Enrichment test server here, Hunter.io against its
// simulator in 62k-2.
package contracttest

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/enrichment"
)

// Caller calls one crm.enrichment operation of the type under test.
type Caller func(op string, args any) (json.RawMessage, error)

// Options say what the suite may look up.
type Options struct {
	// Email is a person the provider knows by email, with Name their name
	// and Domain their company's domain (which it knows too).
	Email, Name, Domain string
	// UnknownEmail and UnknownDomain are a person and a company it does
	// not know.
	UnknownEmail, UnknownDomain string
	// Valid is an address whose mailbox takes mail; Invalid one whose
	// mailbox does not exist ("" skips the step).
	Valid, Invalid string
	// Key is the prefix of the keys the suite looks up under; "ct" when
	// empty. A real run passes a new one each time.
	Key string
}

// Code is the connector error code of err, "" for another error.
func Code(err error) string {
	var ce *connectors.Error
	if errors.As(err, &ce) {
		return ce.Code
	}
	return ""
}

// Run runs the suite: check signs in; person.enrich finds a known person
// by email with their company, the same key gives the same answer, a
// stranger is found false at no cost, no input is invalid;
// company.enrich finds a known company and not a stranger, and refuses a
// non-domain; email.find finds the known person's address; email.verify
// tells a valid mailbox from a missing one; confidence is 0 to 100 and
// costs are never negative.
func Run(t *testing.T, call Caller, o Options) {
	t.Helper()
	if o.Key == "" {
		o.Key = "ct"
	}
	get := func(op string, args any, into any) {
		t.Helper()
		raw, err := call(op, args)
		if err != nil {
			t.Fatalf("%s %v: %v", op, args, err)
		}
		if err := json.Unmarshal(raw, into); err != nil {
			t.Fatalf("%s: the result does not read: %v (%s)", op, err, raw)
		}
	}
	sane := func(op string, conf int, cost float64) {
		t.Helper()
		if conf < 0 || conf > 100 || cost < 0 {
			t.Fatalf("%s: confidence %d, cost %v", op, conf, cost)
		}
	}

	var ok struct{ OK bool }
	get("check", map[string]any{}, &ok)
	if !ok.OK {
		t.Fatal("check: not ok")
	}

	var p enrichment.PersonResult
	args := map[string]any{"key": o.Key + "-p1", "email": o.Email}
	get("person.enrich", args, &p)
	if !p.Found || p.Person == nil || p.Person.Name == "" || p.Person.Company == nil || enrichment.Domain(p.Person.Company.Domain) != o.Domain || p.Confidence == 0 {
		t.Fatalf("person.enrich %s: %+v", o.Email, p)
	}
	sane("person.enrich", p.Confidence, p.Cost)
	first, _ := call("person.enrich", args)
	again, err := call("person.enrich", args)
	if err != nil || string(first) != string(again) {
		t.Fatalf("person.enrich again under the same key: %s / %s %v", first, again, err)
	}
	var none enrichment.PersonResult
	get("person.enrich", map[string]any{"key": o.Key + "-p2", "email": o.UnknownEmail}, &none)
	if none.Found || none.Cost != 0 {
		t.Fatalf("person.enrich %s: %+v", o.UnknownEmail, none)
	}
	if _, err := call("person.enrich", map[string]any{"key": o.Key + "-p3"}); Code(err) != connectors.CodeInvalid {
		t.Fatalf("person.enrich with nothing to go on: %v", err)
	}

	var c enrichment.CompanyResult
	get("company.enrich", map[string]any{"key": o.Key + "-c1", "domain": o.Domain}, &c)
	if !c.Found || c.Company == nil || c.Company.Name == "" || enrichment.Domain(c.Company.Domain) != o.Domain {
		t.Fatalf("company.enrich %s: %+v", o.Domain, c)
	}
	sane("company.enrich", c.Confidence, c.Cost)
	var nc enrichment.CompanyResult
	get("company.enrich", map[string]any{"key": o.Key + "-c2", "domain": o.UnknownDomain}, &nc)
	if nc.Found || nc.Cost != 0 {
		t.Fatalf("company.enrich %s: %+v", o.UnknownDomain, nc)
	}
	if _, err := call("company.enrich", map[string]any{"key": o.Key + "-c3", "domain": "not a domain"}); Code(err) != connectors.CodeInvalid {
		t.Fatalf("company.enrich of a non-domain: %v", err)
	}

	var f enrichment.FindResult
	get("email.find", map[string]any{"key": o.Key + "-f1", "name": o.Name, "domain": o.Domain}, &f)
	if !f.Found || f.Email != o.Email {
		t.Fatalf("email.find %s at %s: %+v", o.Name, o.Domain, f)
	}
	sane("email.find", f.Confidence, f.Cost)

	var v enrichment.Verification
	get("email.verify", map[string]any{"key": o.Key + "-v1", "email": o.Valid}, &v)
	if v.Status != enrichment.Valid || v.Cost < 0 {
		t.Fatalf("email.verify %s: %+v", o.Valid, v)
	}
	if o.Invalid != "" {
		get("email.verify", map[string]any{"key": o.Key + "-v2", "email": o.Invalid}, &v)
		if v.Status != enrichment.Invalid {
			t.Fatalf("email.verify %s: %+v", o.Invalid, v)
		}
	}
}
