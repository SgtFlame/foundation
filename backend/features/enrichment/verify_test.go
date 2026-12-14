package enrichment_test

import (
	"context"
	"testing"

	"github.com/SgtFlame/foundation/backend/features/enrichment"
)

func TestVerifyEmail(t *testing.T) {
	r := enrichment.StaticMX{"northwind.test": {"mx1.northwind.test"}, "gmail.com": {"gmail-smtp-in.l.google.com"}, "nomail.test": {"."}, "flaky.test": nil}
	for email, want := range map[string]string{
		"Ada@Northwind.test":       enrichment.Valid,
		"ada@@northwind.test":      enrichment.Invalid,
		"ada.@northwind.test":      enrichment.Invalid,
		"ada@northwind":            enrichment.Invalid,
		"ada byron@northwind.test": enrichment.Invalid,
		"x@mailinator.com":         enrichment.Disposable,
		"dana@gmail.com":           enrichment.Webmail,
		"x@nowhere.test":           enrichment.Invalid,
		"x@nomail.test":            enrichment.Invalid,
		"x@flaky.test":             enrichment.Unknown,
	} {
		v := enrichment.VerifyEmail(context.Background(), r, email)
		if v.Status != want || v.Reason == "" {
			t.Errorf("%s: %+v, want %s", email, v, want)
		}
	}
	if v := enrichment.VerifyEmail(context.Background(), r, " Ada@Northwind.test "); v.Email != "ada@northwind.test" {
		t.Fatal(v)
	}
}

func TestDomainAndSize(t *testing.T) {
	for in, want := range map[string]string{"https://www.Northwind.test/about?x": "northwind.test", "ada@northwind.test": "northwind.test", "northwind": "", "not a domain": ""} {
		if got := enrichment.Domain(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
	if enrichment.SizeBand(140) != "51-200" || enrichment.SizeBand(0) != "" || enrichment.SizeBand(9000) != "5001+" {
		t.Fatal("bands")
	}
}
