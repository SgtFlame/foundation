package mailfront

import (
	"bytes"
	"context"
	"errors"
	"net"
	"net/mail"
	"net/netip"
	"slices"
	"strings"
	"time"

	"blitiri.com.ar/go/spf"
	"github.com/emersion/go-msgauth/authres"
	"github.com/emersion/go-msgauth/dkim"
	"github.com/emersion/go-msgauth/dmarc"
	"golang.org/x/net/publicsuffix"
)

// Resolver is what of the DNS checking a sender needs; *net.Resolver has it.
type Resolver interface {
	LookupTXT(ctx context.Context, name string) ([]string, error)
	LookupMX(ctx context.Context, name string) ([]*net.MX, error)
	LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error)
	LookupAddr(ctx context.Context, addr string) ([]string, error)
}

// verdict is what the checks of a message found.
type verdict struct {
	results []authres.Result
	// junk is why it goes there, empty when it does not.
	junk string
}

// check looks whether a message is from whom it says (SPF, DKIM and DMARC).
// What cannot be looked up now counts for nothing either way.
func (s *Server) check(ctx context.Context, from netip.Addr, helo, sender string, raw []byte) verdict {
	ctx, done := context.WithTimeout(ctx, 30*time.Second)
	defer done()
	txt := func(name string) ([]string, error) { return s.o.Resolver.LookupTXT(ctx, name) }
	v := verdict{}
	unsure := false

	if sender == "" {
		sender = "postmaster@" + helo
	}
	helo, sender = plainName(helo), plainName(sender)
	_, envelope, _ := cutLast(sender)
	envelope = strings.ToLower(envelope)
	res, _ := spf.CheckHostWithSender(from.AsSlice(), helo, sender, spf.WithContext(ctx), spf.WithResolver(s.o.Resolver))
	v.results = append(v.results, &authres.SPFResult{Value: authres.ResultValue(res), From: sender, Helo: helo})
	unsure = res == spf.TempError

	sigs, _ := dkim.VerifyWithOptions(bytes.NewReader(raw), &dkim.VerifyOptions{LookupTXT: txt, MaxVerifications: 5})
	signed := []string{}
	for _, d := range sigs {
		r := &authres.DKIMResult{Value: authres.ResultPass, Domain: plainName(d.Domain), Identifier: plainName(d.Identifier)}
		switch {
		case d.Err == nil:
			signed = append(signed, strings.ToLower(d.Domain))
		case dkim.IsTempFail(d.Err):
			r.Value, unsure = authres.ResultTempError, true
		case dkim.IsPermFail(d.Err):
			r.Value = authres.ResultPermError
		default:
			r.Value = authres.ResultFail
		}
		v.results = append(v.results, r)
	}
	if len(sigs) == 0 {
		v.results = append(v.results, &authres.DKIMResult{Value: authres.ResultNone})
	}

	domain, err := author(raw)
	domain = plainName(domain)
	if err != nil {
		v.results = append(v.results, &authres.DMARCResult{Value: authres.ResultPermError})
		v.junk = err.Error()
		return v
	}
	policy, rec, err := policyOf(domain, txt)
	d := &authres.DMARCResult{Value: authres.ResultNone, From: domain}
	v.results = append(v.results, d)
	switch {
	case err != nil:
		d.Value = authres.ResultTempError
	case rec == nil:
		// Its domain says nothing: only what SPF forbids outright counts
		if res == spf.Fail && len(signed) == 0 {
			v.junk = "its server may not send for " + envelope
		}
	case res == spf.Pass && aligned(envelope, domain, rec.SPFAlignment),
		slices.ContainsFunc(signed, func(by string) bool { return aligned(by, domain, rec.DKIMAlignment) }):
		d.Value = authres.ResultPass
	case unsure:
		d.Value = authres.ResultTempError
	default:
		d.Value = authres.ResultFail
		if policy != dmarc.PolicyNone {
			v.junk = "it is not from " + domain + ", as that domain can tell"
		}
	}
	return v
}

// plainName leaves out what no domain or usual address has, so that a name a
// stranger made up cannot write a finding of its own into our headers.
func plainName(s string) string {
	return strings.Map(func(r rune) rune {
		if r > 126 || r <= ' ' || strings.ContainsRune(`;"()<>\\,`, r) {
			return -1
		}
		return r
	}, s)
}

// author is the domain of the one address a message says it is from.
func author(raw []byte) (string, error) {
	m, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		return "", errors.New("it has no headers that can be read")
	}
	if len(m.Header["From"]) != 1 {
		return "", errors.New("it does not say whom it is from, or says so twice")
	}
	l, err := m.Header.AddressList("From")
	if err != nil {
		return "", errors.New("whom it is from cannot be read")
	}
	domain := ""
	for _, a := range l {
		_, d, _ := cutLast(a.Address)
		if d = strings.ToLower(d); d == "" || domain != "" && d != domain {
			return "", errors.New("it says it is from several domains")
		}
		domain = d
	}
	return domain, nil
}

func cutLast(a string) (string, string, bool) {
	i := strings.LastIndexByte(a, '@')
	if i < 0 {
		return a, "", false
	}
	return a[:i], a[i+1:], true
}

// whole is the domain somebody registered: example.co.uk of
// mail.example.co.uk.
func whole(domain string) string {
	if d, err := publicsuffix.EffectiveTLDPlusOne(domain); err == nil {
		return d
	}
	return domain
}

// policyOf is what a domain, or the whole one it is part of, asks for mail
// that is not from it; no record when it says nothing.
func policyOf(domain string, txt func(string) ([]string, error)) (dmarc.Policy, *dmarc.Record, error) {
	for i, d := range []string{domain, whole(domain)} {
		if i == 1 && d == domain {
			break
		}
		r, err := dmarc.LookupWithOptions(d, &dmarc.LookupOptions{LookupTXT: txt})
		if err != nil {
			if dmarc.IsTempFail(err) {
				return "", nil, err
			}
			continue
		}
		if i == 1 && r.SubdomainPolicy != "" {
			return r.SubdomainPolicy, r, nil
		}
		return r.Policy, r, nil
	}
	return "", nil, nil
}

func aligned(by, domain string, mode dmarc.AlignmentMode) bool {
	return by == domain || mode != dmarc.AlignmentStrict && whole(by) == whole(domain)
}

// listed says whether an address is on the blocklist. A list that refuses
// to answer us (127.255.255.x) lists nobody.
func (s *Server) listed(ctx context.Context, a netip.Addr) bool {
	if s.o.Blocklist == "" || !a.Is4() || a.IsPrivate() || a.IsLoopback() {
		return false
	}
	ctx, done := context.WithTimeout(ctx, 5*time.Second)
	defer done()
	b := a.As4()
	slices.Reverse(b[:])
	got, _ := s.o.Resolver.LookupIPAddr(ctx, netip.AddrFrom4(b).String()+"."+s.o.Blocklist)
	return slices.ContainsFunc(got, func(g net.IPAddr) bool {
		v := g.IP.To4()
		return v != nil && v[0] == 127 && v[1] == 0
	})
}

// cleaned leaves out the headers that claim to be our own findings, and
// counts how many servers a message went through.
func cleaned(raw []byte, host string) (out []byte, hops int) {
	head, body := raw, []byte(nil)
	if i := bytes.Index(raw, []byte("\r\n\r\n")); i >= 0 {
		head, body = raw[:i+2], raw[i+2:]
	}
	out = make([]byte, 0, len(raw))
	for len(head) > 0 {
		// A field with the lines that continue it
		end := 0
		for {
			i := bytes.IndexByte(head[end:], '\n')
			if i < 0 {
				end = len(head)
				break
			}
			end += i + 1
			if end >= len(head) || head[end] != ' ' && head[end] != '\t' {
				break
			}
		}
		field := head[:end]
		head = head[end:]
		name, value, _ := bytes.Cut(field, []byte(":"))
		switch strings.ToLower(string(bytes.TrimSpace(name))) {
		case "received":
			hops++
		case "authentication-results":
			id, _, _ := strings.Cut(string(value), ";")
			if f := strings.Fields(id); len(f) > 0 && strings.EqualFold(f[0], host) {
				continue
			}
		case "return-path", "x-axiom-junk":
			continue
		}
		out = append(out, field...)
	}
	return append(out, body...), hops
}
