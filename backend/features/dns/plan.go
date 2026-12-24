package dns

import (
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"github.com/SgtFlame/foundation/backend/features/connectors"
)

// Apex is the name of a zone's own records.
const Apex = "@"

// DefaultTTL is a record's time to live when none is given, in seconds.
const DefaultTTL = 3600

// Types are the record types the contract writes.
var Types = []string{"A", "AAAA", "CAA", "CNAME", "MX", "NS", "SRV", "TXT"}

// Record is a record set: every value of one type at one name.
type Record struct {
	// Name is relative to the zone, @ for the zone itself.
	Name string `json:"name"`
	Type string `json:"type"`
	TTL  int    `json:"ttl,omitempty"`
	// Values are texts as a zone file has them: "10 mail.example.com" for
	// an MX, "0 issue letsencrypt.org" for a CAA; a TXT's is its whole
	// text, unquoted.
	Values []string `json:"values"`
	// Owner is who of Axiom's keeps the whole set (mail, domains); empty for
	// one made by hand, or shared with somebody's.
	Owner string `json:"owner,omitempty"`
	// Revision is the provider's, for a write that replaces only what was
	// read.
	Revision string `json:"revision,omitempty"`
}

// Want is a record set to have.
type Want struct {
	Record
	// Take replaces a set somebody made by hand; without it that one is
	// left as it is.
	Take bool `json:"take,omitempty"`
}

// Removal is a record set, or the texts of a TXT one, to have no more.
type Removal struct {
	Name   string   `json:"name"`
	Type   string   `json:"type"`
	Values []string `json:"values,omitempty"`
	Take   bool     `json:"take,omitempty"`
}

// What applying did to a record set.
const (
	Same    = "same"    // it was as wanted
	Made    = "made"    // there was none
	Changed = "changed" // ours, brought up to date
	Removed = "removed"
	Kept    = "kept" // somebody made another by hand, which stands
)

// Outcome is what applying did, or would do, to one record set.
type Outcome struct {
	Name    string `json:"name"`
	Type    string `json:"type"`
	Outcome string `json:"outcome"`
	// Found is what was there before, each with its type where that is
	// another one.
	Found []string `json:"found,omitempty"`
	// Why says why a set was kept.
	Why string `json:"why,omitempty"`
}

func bad(format string, a ...any) error {
	return connectors.Errorf(connectors.CodeInvalid, format, a...)
}

// Zone name and record name rules.
func label(s string) bool {
	if s == "" || len(s) > 63 {
		return false
	}
	for i, r := range s {
		ok := r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_' || (r == '-' && i > 0 && i < len(s)-1)
		if !ok {
			return false
		}
	}
	return true
}

// ZoneName checks a domain's name and gives it in lower case without a
// last dot.
func ZoneName(s string) (string, error) {
	n := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(s)), ".")
	parts := strings.Split(n, ".")
	if len(parts) < 2 || len(n) > 253 || strings.Contains(n, "_") || !slices.ContainsFunc([]byte(parts[len(parts)-1]), func(b byte) bool { return b >= 'a' && b <= 'z' }) {
		return "", bad("%q is not a domain, such as example.com", s)
	}
	for _, p := range parts {
		if !label(p) {
			return "", bad("%q is not a domain, such as example.com", s)
		}
	}
	return n, nil
}

func recordName(s string) (string, error) {
	n := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(s)), ".")
	if n == "" || n == Apex {
		return Apex, nil
	}
	for i, p := range strings.Split(n, ".") {
		if !label(p) && !(i == 0 && p == "*") {
			return "", bad("%q is not a name in a zone, such as www or @", s)
		}
	}
	return n, nil
}

func host(s string) (string, error) {
	n := strings.TrimSuffix(strings.ToLower(s), ".")
	for _, p := range strings.Split(n, ".") {
		if !label(p) {
			return "", bad("%q is not a host name", s)
		}
	}
	return n, nil
}

func number(s string, most int) (string, error) {
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 || n > most {
		return "", bad("%q is not a number from 0 to %d", s, most)
	}
	return strconv.Itoa(n), nil
}

// value checks one value and gives it as every provider writes it, so two
// are the same when their texts are.
func value(typ, v string) (string, error) {
	if typ != "TXT" {
		v = strings.TrimSpace(v)
	}
	f := strings.Fields(v)
	fields := func(n int, like string) error {
		if len(f) != n {
			return bad("%q is not %s's value, such as %s", v, typ, like)
		}
		return nil
	}
	switch typ {
	case "A", "AAAA":
		ip, err := netip.ParseAddr(v)
		if err != nil || ip.Zone() != "" || ip.Is4() != (typ == "A") {
			return "", bad("%q is not an %s address", v, map[string]string{"A": "IPv4", "AAAA": "IPv6"}[typ])
		}
		return ip.String(), nil
	case "CNAME", "NS":
		if err := fields(1, "www.example.com"); err != nil {
			return "", err
		}
		return host(v)
	case "MX":
		if err := fields(2, "10 mail.example.com"); err != nil {
			return "", err
		}
		p, err := number(f[0], 65535)
		if err != nil {
			return "", err
		}
		h, err := host(f[1])
		return p + " " + h, err
	case "SRV":
		if err := fields(4, "10 5 443 host.example.com"); err != nil {
			return "", err
		}
		for i := range 3 {
			n, err := number(f[i], 65535)
			if err != nil {
				return "", err
			}
			f[i] = n
		}
		h, err := host(f[3])
		f[3] = h
		return strings.Join(f, " "), err
	case "CAA":
		if len(f) < 3 {
			return "", fields(3, "0 issue letsencrypt.org")
		}
		n, err := number(f[0], 255)
		if err != nil {
			return "", err
		}
		return n + " " + strings.ToLower(f[1]) + " " + strings.Trim(strings.Join(f[2:], " "), `"`), nil
	case "TXT":
		if v == "" || len(v) > 4096 {
			return "", bad("a TXT record's text is 1 to 4096 bytes")
		}
		if strings.ContainsFunc(v, func(r rune) bool { return r < ' ' || r > '~' }) {
			return "", bad("a TXT record's text is plain ASCII on one line")
		}
		return v, nil
	}
	return "", bad("%q is not a record type: %s", typ, strings.Join(Types, ", "))
}

// Normalize checks a record set and gives it in the one form two equal
// ones share.
func Normalize(r Record) (Record, error) {
	var err error
	if r.Name, err = recordName(r.Name); err != nil {
		return r, err
	}
	r.Type = strings.ToUpper(strings.TrimSpace(r.Type))
	if !slices.Contains(Types, r.Type) {
		return r, bad("%q is not a record type: %s", r.Type, strings.Join(Types, ", "))
	}
	if r.TTL != 0 && (r.TTL < 60 || r.TTL > 604800) {
		return r, bad("a time to live is 60 to 604800 seconds, not %d", r.TTL)
	}
	if len(r.Values) == 0 {
		return r, bad("%s %s needs a value", r.Type, r.Name)
	}
	out := []string{}
	for _, v := range r.Values {
		n, err := value(r.Type, v)
		if err != nil {
			return r, err
		}
		if !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	if r.Type == "CNAME" {
		if len(out) != 1 {
			return r, bad("a CNAME has one value")
		}
		if r.Name == Apex {
			return r, bad("a domain itself cannot be a CNAME: use A or AAAA")
		}
	}
	if r.Name == Apex && r.Type == "NS" {
		return r, bad("a zone's own name servers are its provider's")
	}
	r.Values = out
	return r, nil
}

func sameValues(a, b []string) bool {
	x, y := slices.Clone(a), slices.Clone(b)
	slices.Sort(x)
	slices.Sort(y)
	return slices.Equal(x, y)
}

type setKey struct{ name, typ string }

// Plan works out what to write and delete so that the zone's records are
// as wanted, and what happens to each: only sets that are Axiom's are
// changed, except that a TXT set is shared (our texts are added beside
// others, and removed from them), and that a domain has one SPF record,
// to which what we need is added. A set made by hand that stands in the
// way is kept, unless its want says take. It changes nothing itself.
func Plan(have []Record, set []Want, remove []Removal) (put, del []Record, out []Outcome, err error) {
	was := map[setKey]Record{}
	for _, r := range have {
		was[setKey{r.Name, r.Type}] = r
	}
	now := map[setKey]Record{}
	for k, r := range was {
		r.Values = slices.Clone(r.Values)
		now[k] = r
	}
	for _, m := range remove {
		n, err := recordName(m.Name)
		if err != nil {
			return nil, nil, nil, err
		}
		k := setKey{n, strings.ToUpper(strings.TrimSpace(m.Type))}
		if !slices.Contains(Types, k.typ) || (k.name == Apex && k.typ == "NS") {
			return nil, nil, nil, bad("%s %s cannot be removed", m.Type, m.Name)
		}
		out = append(out, takeOut(now, k, m))
	}
	for _, w := range set {
		r, err := Normalize(w.Record)
		if err != nil {
			return nil, nil, nil, err
		}
		w.Record = r
		out = append(out, putIn(now, w))
	}
	for k, r := range now {
		old, there := was[k]
		if !there || !sameValues(old.Values, r.Values) || old.TTL != r.TTL || old.Owner != r.Owner {
			r.Revision = old.Revision
			put = append(put, r)
		}
	}
	for k, r := range was {
		if _, ok := now[k]; !ok {
			del = append(del, r)
		}
	}
	order := func(a, b Record) int { return strings.Compare(a.Name+" "+a.Type, b.Name+" "+b.Type) }
	slices.SortFunc(put, order)
	slices.SortFunc(del, order)
	return put, del, out, nil
}

func takeOut(now map[setKey]Record, k setKey, m Removal) Outcome {
	o := Outcome{Name: k.name, Type: k.typ, Outcome: Same}
	r, ok := now[k]
	if !ok {
		return o
	}
	o.Found = slices.Clone(r.Values)
	if k.typ == "TXT" && len(m.Values) > 0 {
		left := []string{}
		for _, v := range r.Values {
			if slices.Contains(m.Values, v) {
				continue
			}
			for _, x := range m.Values {
				if isSPF(v) && isSPF(x) {
					v = withoutSPF(v, x)
				}
			}
			if v != "" {
				left = append(left, v)
			}
		}
		if sameValues(left, r.Values) {
			return o
		}
		o.Outcome = Removed
		if len(left) == 0 {
			delete(now, k)
		} else {
			r.Values = left
			now[k] = r
		}
		return o
	}
	if r.Owner == "" && !m.Take {
		o.Outcome, o.Why = Kept, "it was made by hand"
		return o
	}
	delete(now, k)
	o.Outcome = Removed
	return o
}

func putIn(now map[setKey]Record, w Want) Outcome {
	k := setKey{w.Name, w.Type}
	o := Outcome{Name: k.name, Type: k.typ}
	// A CNAME stands alone at its name
	var others []setKey
	for _, x := range sortedKeys(now) {
		if x.name == k.name && x.typ != k.typ && (k.typ == "CNAME" || x.typ == "CNAME") {
			others = append(others, x)
		}
	}
	for _, x := range others {
		for _, v := range now[x].Values {
			o.Found = append(o.Found, x.typ+" "+v)
		}
	}
	if len(others) > 0 && !w.Take {
		o.Outcome, o.Why = Kept, "a CNAME cannot share its name with other records"
		return o
	}
	for _, x := range others {
		delete(now, x)
	}
	r, there := now[k]
	if !there {
		w.TTL = ttlOr(w.TTL, DefaultTTL)
		now[k] = w.Record
		o.Outcome = Made
		if len(others) > 0 {
			o.Outcome = Changed
		}
		return o
	}
	o.Found = append(o.Found, r.Values...)
	next := r
	next.TTL = ttlOr(w.TTL, r.TTL)
	if k.typ == "TXT" {
		vs, why := addTexts(r, w)
		if why != "" {
			o.Outcome, o.Why = Kept, why
			return o
		}
		next.Values = vs
		if r.Owner == "" {
			next.TTL = r.TTL // a set shared with somebody's keeps its own
		}
	} else {
		same := sameValues(r.Values, w.Values)
		if !same && r.Owner == "" && !w.Take {
			o.Outcome, o.Why = Kept, "one made by hand has another value"
			return o
		}
		switch {
		case !same || w.Take:
			next.Owner, next.Values = w.Owner, w.Values
		case r.Owner == "":
			next.TTL = r.TTL // as wanted, and somebody's: left alone
		}
	}
	o.Outcome = Same
	if !sameValues(r.Values, next.Values) || r.TTL != next.TTL || r.Owner != next.Owner {
		o.Outcome = Changed
		now[k] = next
	}
	return o
}

func ttlOr(ttl, or int) int {
	if ttl > 0 {
		return ttl
	}
	return or
}

func sortedKeys(m map[setKey]Record) []setKey {
	out := make([]setKey, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.SortFunc(out, func(a, b setKey) int { return strings.Compare(a.name+" "+a.typ, b.name+" "+b.typ) })
	return out
}

func isSPF(v string) bool {
	l := strings.ToLower(v)
	return l == "v=spf1" || strings.HasPrefix(l, "v=spf1 ")
}

func isDMARC(v string) bool { return strings.HasPrefix(strings.ToLower(v), "v=dmarc1") }

// addTexts adds the wanted texts to a TXT set: the one SPF record takes
// what ours needs, and the one DMARC record is somebody's to keep.
func addTexts(r Record, w Want) (values []string, why string) {
	out := slices.Clone(r.Values)
	for _, v := range w.Values {
		if slices.Contains(out, v) {
			continue
		}
		only := func(is func(string) bool) (int, int) {
			at, n := -1, 0
			for i, x := range out {
				if is(x) {
					at, n = i, n+1
				}
			}
			return at, n
		}
		switch {
		case isSPF(v):
			switch at, n := only(isSPF); n {
			case 0:
				out = append(out, v)
			case 1:
				out[at] = withSPF(out[at], v)
			default:
				return nil, "it has more than one SPF record, which receivers refuse: remove one"
			}
		case isDMARC(v):
			at, n := only(isDMARC)
			switch {
			case n == 0:
				out = append(out, v)
			case n == 1 && (r.Owner != "" || w.Take):
				out[at] = v
			default:
				return nil, "a DMARC record made by hand has another value"
			}
		default:
			out = append(out, v)
		}
	}
	return out, ""
}

// withSPF is an SPF record with what another names added after its
// version, its own rule for all others kept.
func withSPF(have, add string) string {
	h := strings.Fields(have)
	fresh := []string{}
	for _, m := range strings.Fields(add)[1:] {
		if !isAll(m) && !slices.Contains(h, m) {
			fresh = append(fresh, m)
		}
	}
	return strings.Join(append(append([]string{h[0]}, fresh...), h[1:]...), " ")
}

// withoutSPF is an SPF record without what another names; empty when that
// leaves nothing it lets send.
func withoutSPF(have, gone string) string {
	h, g := strings.Fields(have), strings.Fields(gone)[1:]
	left, lets := []string{h[0]}, false
	for _, m := range h[1:] {
		if !isAll(m) && slices.Contains(g, m) {
			continue
		}
		left, lets = append(left, m), lets || !isAll(m)
	}
	if !lets && len(left) < len(h) {
		return ""
	}
	return strings.Join(left, " ")
}

func isAll(m string) bool { return strings.TrimLeft(strings.ToLower(m), "+-~?") == "all" }
