package gtmprefs

import (
	"strconv"
	"strings"
	"testing"
	"time"
)

// A token names one contact of one tenant until it expires: a forged,
// expired, edited or another key's token is refused.
func TestToken(t *testing.T) {
	k := []byte("0123456789abcdef0123456789abcdef")
	at := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	tok, err := Make(k, 7, "124233011704669968", at.Add(TTL))
	if err != nil {
		t.Fatal(err)
	}
	if tn, c, err := Parse(k, tok, at); err != nil || tn != 7 || c != "124233011704669968" {
		t.Fatalf("parse: %d %q %v", tn, c, err)
	}
	if tn, ok := TenantOf(tok); !ok || tn != 7 {
		t.Errorf("tenant of %q: %d %v", tok, tn, ok)
	}
	// an id with - and _ round-trips
	odd, _ := Make(k, 7, "a_b-c", at.Add(time.Hour))
	if _, c, err := Parse(k, odd, at); err != nil || c != "a_b-c" {
		t.Errorf("odd id: %q %v", c, err)
	}
	other, _ := Make(k, 7, "124233011704669969", at.Add(TTL))
	sig := tok[strings.LastIndex(tok, "_"):]
	forgedContact := other[:strings.LastIndex(other, "_")] + sig
	forgedTenant := "p8" + tok[2:]
	longer := strings.Replace(tok, "_"+itoa(at.Add(TTL).Unix())+"_", "_"+itoa(at.Add(2*TTL).Unix())+"_", 1)
	for name, c := range map[string]struct {
		tok  string
		at   time.Time
		key  []byte
		want error
	}{
		"another contact with this signature": {forgedContact, at, k, ErrForged},
		"another tenant":                      {forgedTenant, at, k, ErrForged},
		"a later expiry":                      {longer, at, k, ErrForged},
		"another key":                         {tok, at, []byte("another key, another key, another"), ErrForged},
		"expired":                             {tok, at.Add(TTL), k, ErrExpired},
		"no signature":                        {tok[:strings.LastIndex(tok, "_")], at, k, ErrMalformed},
		"not ours":                            {"r7_abc", at, k, ErrMalformed},
		"empty":                               {"", at, k, ErrMalformed},
		"bad id":                              {"p7_a.b_99999999999_0123456789abcdef0123456789abcdef", at, k, ErrMalformed},
	} {
		if _, _, err := Parse(c.key, c.tok, c.at); err != c.want {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
	if _, err := Make(k, 7, "a.b", at); err == nil {
		t.Errorf("an id with a dot made a token")
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
