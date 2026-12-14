package dnscheck_test

import (
	"context"
	"errors"
	"net"
	"testing"

	"github.com/SgtFlame/foundation/backend/features/mailbulk"
	"github.com/SgtFlame/foundation/backend/features/mailbulk/dnscheck"
)

type fake struct {
	txt   map[string][]string
	cname map[string]string
	down  bool
}

func (f fake) LookupTXT(_ context.Context, n string) ([]string, error) {
	if f.down {
		return nil, errors.New("timeout")
	}
	if v, ok := f.txt[n]; ok {
		return v, nil
	}
	return nil, &net.DNSError{Name: n, IsNotFound: true}
}

func (f fake) LookupCNAME(_ context.Context, n string) (string, error) {
	if v, ok := f.cname[n]; ok {
		return v, nil
	}
	return "", &net.DNSError{Name: n, IsNotFound: true}
}

var recs = []mailbulk.Record{
	{Type: "CNAME", Name: "a._domainkey.ledgerly.test", Value: "a.dkim.amazonses.com", Purpose: "dkim"},
	{Type: "CNAME", Name: "b._domainkey.ledgerly.test", Value: "b.dkim.amazonses.com", Purpose: "dkim"},
}

func status(r dnscheck.Report) map[string]string {
	out := map[string]string{}
	for _, c := range r.Checks {
		out[c.Host] = c.Status
	}
	return out
}

func TestAllGood(t *testing.T) {
	r := dnscheck.Run(context.Background(), fake{
		txt:   map[string][]string{"ledgerly.test": {"google-site-verification=x", "v=spf1 include:_spf.google.com ~all"}, "_dmarc.ledgerly.test": {"v=DMARC1; p=quarantine; rua=mailto:d@ledgerly.test"}},
		cname: map[string]string{"a._domainkey.ledgerly.test": "a.dkim.amazonses.com.", "b._domainkey.ledgerly.test": "B.dkim.amazonses.com"},
	}, "Ledgerly.test", recs)
	if !r.Ready || len(r.Checks) != 4 {
		t.Fatalf("%+v", r)
	}
	for _, c := range r.Checks {
		if c.Status != dnscheck.OK || c.Fix != "" {
			t.Fatalf("%+v", c)
		}
	}
}

func TestProblems(t *testing.T) {
	r := dnscheck.Run(context.Background(), fake{
		txt:   map[string][]string{"ledgerly.test": {"v=spf1 a ~all", "v=spf1 mx -all"}},
		cname: map[string]string{"a._domainkey.ledgerly.test": "elsewhere.example."},
	}, "ledgerly.test", recs)
	s := status(r)
	if r.Ready || s["a._domainkey.ledgerly.test"] != dnscheck.Wrong || s["b._domainkey.ledgerly.test"] != dnscheck.Missing || s["ledgerly.test"] != dnscheck.Wrong || s["_dmarc.ledgerly.test"] != dnscheck.Missing {
		t.Fatalf("%v", s)
	}
	for _, c := range r.Checks {
		if c.Fix == "" {
			t.Fatalf("no fix for %+v", c)
		}
	}
	// no SPF is a warning, p=none too: ready
	r = dnscheck.Run(context.Background(), fake{
		txt:   map[string][]string{"_dmarc.ledgerly.test": {"v=DMARC1; p=none"}},
		cname: map[string]string{"a._domainkey.ledgerly.test": "a.dkim.amazonses.com", "b._domainkey.ledgerly.test": "b.dkim.amazonses.com"},
	}, "ledgerly.test", recs)
	if s := status(r); !r.Ready || s["ledgerly.test"] != dnscheck.Warn || s["_dmarc.ledgerly.test"] != dnscheck.Warn {
		t.Fatalf("%v %v", r.Ready, s)
	}
	// DNS down: unknown, not ready
	r = dnscheck.Run(context.Background(), fake{down: true}, "ledgerly.test", nil)
	if s := status(r); r.Ready || s["_dmarc.ledgerly.test"] != dnscheck.Unknown {
		t.Fatalf("%v", s)
	}
}

// Static resolves only what it holds, case and a final dot aside.
func TestStatic(t *testing.T) {
	s := dnscheck.Static{TXT: map[string][]string{"ledgerly.test": {"v=spf1 include:amazonses.com ~all"}, "_dmarc.ledgerly.test": {"v=DMARC1; p=none"}},
		CNAME: map[string]string{"a._domainkey.ledgerly.test": "a.dkim.amazonses.com", "b._domainkey.ledgerly.test": "b.dkim.amazonses.com"}}
	rep := dnscheck.Run(context.Background(), s, "Ledgerly.test.", recs)
	if !rep.Ready {
		t.Fatalf("not ready: %+v", rep)
	}
	if _, err := s.LookupCNAME(context.Background(), "nope.test"); err == nil {
		t.Errorf("a name it does not hold resolved")
	}
}
