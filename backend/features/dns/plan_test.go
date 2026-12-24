package dns_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/SgtFlame/foundation/backend/features/dns"
)

func rec(owner, name, typ string, values ...string) dns.Record {
	return dns.Record{Name: name, Type: typ, TTL: 3600, Values: values, Owner: owner, Revision: "r1"}
}

func want(name, typ string, values ...string) dns.Want {
	return dns.Want{Record: dns.Record{Name: name, Type: typ, Values: values, Owner: "mail"}}
}

func TestPlan(t *testing.T) {
	spf := "v=spf1 include:spf.protection.outlook.com -all"
	take := func(w dns.Want) dns.Want { w.Take = true; return w }
	for name, c := range map[string]struct {
		have    []dns.Record
		set     []dns.Want
		remove  []dns.Removal
		outcome string
		after   string // "NAME TYPE values (owner)" of what is written, "-" what is deleted
	}{
		"made":                        {nil, []dns.Want{want("Mail", "mx", "10 MX.example.com.")}, nil, dns.Made, "mail MX 10 mx.example.com (mail)"},
		"same":                        {[]dns.Record{rec("mail", "@", "MX", "10 mx.example.com")}, []dns.Want{want("", "MX", "10 mx.example.com")}, nil, dns.Same, ""},
		"same by hand":                {[]dns.Record{rec("", "@", "MX", "10 mx.example.com")}, []dns.Want{want("@", "MX", "10 mx.example.com")}, nil, dns.Same, ""},
		"ours changed":                {[]dns.Record{rec("mail", "@", "MX", "10 old.example.com")}, []dns.Want{want("@", "MX", "10 mx.example.com")}, nil, dns.Changed, "@ MX 10 mx.example.com (mail)"},
		"by hand kept":                {[]dns.Record{rec("", "@", "MX", "10 old.example.com")}, []dns.Want{want("@", "MX", "10 mx.example.com")}, nil, dns.Kept, ""},
		"by hand taken":               {[]dns.Record{rec("", "@", "MX", "10 old.example.com")}, []dns.Want{take(want("@", "MX", "10 mx.example.com"))}, nil, dns.Changed, "@ MX 10 mx.example.com (mail)"},
		"text beside others":          {[]dns.Record{rec("", "@", "TXT", "google=1")}, []dns.Want{want("@", "TXT", "ms=2")}, nil, dns.Changed, "@ TXT google=1|ms=2 ()"},
		"spf added to the one there":  {[]dns.Record{rec("", "@", "TXT", "google=1", "v=spf1 include:_spf.google.com ~all")}, []dns.Want{want("@", "TXT", spf)}, nil, dns.Changed, "@ TXT google=1|v=spf1 include:spf.protection.outlook.com include:_spf.google.com ~all ()"},
		"spf there already":           {[]dns.Record{rec("", "@", "TXT", "v=spf1 include:_spf.google.com include:spf.protection.outlook.com ~all")}, []dns.Want{want("@", "TXT", spf)}, nil, dns.Same, ""},
		"two spf records":             {[]dns.Record{rec("", "@", "TXT", "v=spf1 a -all", "v=spf1 mx -all")}, []dns.Want{want("@", "TXT", spf)}, nil, dns.Kept, ""},
		"dmarc by hand kept":          {[]dns.Record{rec("", "_dmarc", "TXT", "v=DMARC1; p=reject")}, []dns.Want{want("_dmarc", "TXT", "v=DMARC1; p=none")}, nil, dns.Kept, ""},
		"dmarc ours changed":          {[]dns.Record{rec("mail", "_dmarc", "TXT", "v=DMARC1; p=none")}, []dns.Want{want("_dmarc", "TXT", "v=DMARC1; p=reject")}, nil, dns.Changed, "_dmarc TXT v=DMARC1; p=reject (mail)"},
		"cname beside others kept":    {[]dns.Record{rec("mail", "www", "A", "192.0.2.1")}, []dns.Want{want("www", "CNAME", "x.example.com")}, nil, dns.Kept, ""},
		"cname taken from others":     {[]dns.Record{rec("", "www", "A", "192.0.2.1")}, []dns.Want{take(want("www", "CNAME", "x.example.com"))}, nil, dns.Changed, "www CNAME x.example.com (mail)|- www A"},
		"removed":                     {[]dns.Record{rec("mail", "@", "MX", "10 mx.example.com")}, nil, []dns.Removal{{Name: "@", Type: "MX"}}, dns.Removed, "- @ MX"},
		"by hand not removed":         {[]dns.Record{rec("", "@", "MX", "10 mx.example.com")}, nil, []dns.Removal{{Name: "@", Type: "MX"}}, dns.Kept, ""},
		"nothing to remove":           {nil, nil, []dns.Removal{{Name: "@", Type: "MX"}}, dns.Same, ""},
		"our texts removed":           {[]dns.Record{rec("", "@", "TXT", "google=1", "v=spf1 include:spf.protection.outlook.com include:_spf.google.com ~all")}, nil, []dns.Removal{{Name: "@", Type: "TXT", Values: []string{spf}}}, dns.Removed, "@ TXT google=1|v=spf1 include:_spf.google.com ~all ()"},
		"an spf of ours alone is all": {[]dns.Record{rec("mail", "@", "TXT", spf)}, nil, []dns.Removal{{Name: "@", Type: "TXT", Values: []string{spf}}}, dns.Removed, "- @ TXT"},
	} {
		put, del, out, err := dns.Plan(c.have, c.set, c.remove)
		if err != nil || len(out) != 1 {
			t.Errorf("%s: %v %v", name, out, err)
			continue
		}
		var got []string
		for _, r := range put {
			got = append(got, r.Name+" "+r.Type+" "+strings.Join(r.Values, "|")+" ("+r.Owner+")")
			if len(c.have) > 0 && c.have[0].Type == r.Type && r.Revision != "r1" {
				t.Errorf("%s: written without the revision it read", name)
			}
		}
		for _, r := range del {
			got = append(got, "- "+r.Name+" "+r.Type)
		}
		if out[0].Outcome != c.outcome || strings.Join(got, "|") != c.after {
			t.Errorf("%s: %s %q, want %s %q", name, out[0].Outcome, got, c.outcome, c.after)
		}
		if c.outcome == dns.Kept && out[0].Why == "" {
			t.Errorf("%s: kept without saying why", name)
		}
		// Applied, the same wants change nothing more
		if c.outcome != dns.Kept && len(c.set) > 0 {
			next := append([]dns.Record{}, put...)
			if len(put) == 0 {
				next = c.have
			}
			if p, d, o, _ := dns.Plan(next, c.set, nil); len(p)+len(d) > 0 || o[0].Outcome != dns.Same {
				t.Errorf("%s: a second time: %v %v %v", name, p, d, o)
			}
		}
	}
}

func TestNormalize(t *testing.T) {
	for _, r := range []dns.Record{
		{Name: "a b", Type: "A", Values: []string{"192.0.2.1"}}, {Name: "www", Type: "A", Values: []string{"::1"}}, {Name: "www", Type: "AAAA", Values: []string{"192.0.2.1"}},
		{Name: "@", Type: "CNAME", Values: []string{"x.example.com"}}, {Name: "@", Type: "NS", Values: []string{"ns.example.com"}}, {Name: "x", Type: "PTR", Values: []string{"x"}},
		{Name: "@", Type: "MX", Values: []string{"mail.example.com"}}, {Name: "@", Type: "TXT"}, {Name: "x", Type: "CNAME", Values: []string{"a.example.com", "b.example.com"}},
		{Name: "x", Type: "A", TTL: 5, Values: []string{"192.0.2.1"}}, {Name: "x.*", Type: "A", Values: []string{"192.0.2.1"}},
	} {
		if got, err := dns.Normalize(r); err == nil {
			t.Errorf("%+v passed as %+v", r, got)
		}
	}
	got, err := dns.Normalize(dns.Record{Name: "*.Apps", Type: "caa", Values: []string{`0 ISSUE "letsencrypt.org"`, "0 issue letsencrypt.org"}})
	if err != nil || !reflect.DeepEqual(got, dns.Record{Name: "*.apps", Type: "CAA", Values: []string{"0 issue letsencrypt.org"}}) {
		t.Errorf("%+v %v", got, err)
	}
	for in, out := range map[string]string{" Example.COM. ": "example.com", "example": "", "a_b.com": "", "-a.com": "", "http://a.com": "", "10.0.0.1": "", "xn--caf-dma.com": "xn--caf-dma.com"} {
		if got, err := dns.ZoneName(in); got != out || (err == nil) != (out != "") {
			t.Errorf("ZoneName(%q) = %q %v", in, got, err)
		}
	}
}
