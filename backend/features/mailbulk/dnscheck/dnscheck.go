// Package dnscheck checks a sending domain's DNS the way receiving mail
// servers will (forge 62c-1b): the records the provider asked for (DKIM
// CNAMEs or TXTs, from identity.status), one SPF record, and a DMARC
// policy, which Gmail and Yahoo require of bulk senders. Each check says
// in plain words what to fix. DNS is read through a Resolver, so tests
// and the page that shows it never depend on the network.
package dnscheck

import (
	"context"
	"errors"
	"net"
	"slices"
	"strconv"
	"strings"

	"github.com/SgtFlame/foundation/backend/features/mailbulk"
)

// Resolver reads DNS; net.DefaultResolver is one.
type Resolver interface {
	LookupTXT(ctx context.Context, name string) ([]string, error)
	LookupCNAME(ctx context.Context, name string) (string, error)
}

// The statuses of a check.
const (
	OK      = "ok"      // as it should be
	Missing = "missing" // not published
	Wrong   = "wrong"   // published with another value, or broken
	Warn    = "warn"    // works, but could be better
	Unknown = "unknown" // DNS could not be read
)

// Check is one record checked.
type Check struct {
	Name    string   `json:"name"` // spf, dmarc, dkim
	Type    string   `json:"type"` // TXT, CNAME
	Host    string   `json:"host"` // where it is looked up
	Want    string   `json:"want,omitempty"`
	Found   []string `json:"found"`
	Status  string   `json:"status"`
	Fix     string   `json:"fix,omitempty"` // what to do, in plain words
	Blocker bool     `json:"blocker"`       // sending should wait for it
}

// Report is a domain's checks; Ready when no blocker fails.
type Report struct {
	Domain string  `json:"domain"`
	Ready  bool    `json:"ready"`
	Checks []Check `json:"checks"`
}

func norm(s string) string { return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(s)), ".") }

func notFound(err error) bool {
	var de *net.DNSError
	return errors.As(err, &de) && de.IsNotFound
}

// Run checks domain, with the records identity.status gave.
func Run(ctx context.Context, r Resolver, domain string, records []mailbulk.Record) Report {
	domain = norm(domain)
	rep := Report{Domain: domain, Ready: true}
	add := func(c Check) {
		if c.Found == nil {
			c.Found = []string{}
		}
		if c.Blocker && c.Status != OK && c.Status != Warn {
			rep.Ready = false
		}
		rep.Checks = append(rep.Checks, c)
	}
	for _, rec := range records {
		c := Check{Name: rec.Purpose, Type: strings.ToUpper(rec.Type), Host: norm(rec.Name), Want: rec.Value, Blocker: true}
		if c.Name == "" {
			c.Name = "record"
		}
		switch c.Type {
		case "CNAME":
			got, err := r.LookupCNAME(ctx, c.Host)
			switch {
			case err != nil && !notFound(err):
				c.Status, c.Fix = Unknown, "DNS could not be read just now; check again in a minute."
			case err != nil || norm(got) == c.Host || got == "":
				c.Status, c.Fix = Missing, "Add a CNAME record named "+c.Host+" pointing to "+norm(rec.Value)+" at your DNS host."
			case norm(got) != norm(rec.Value):
				c.Found = []string{norm(got)}
				c.Status, c.Fix = Wrong, "The CNAME "+c.Host+" points to "+norm(got)+"; change it to "+norm(rec.Value)+"."
			default:
				c.Found, c.Status = []string{norm(got)}, OK
			}
		default: // TXT
			got, err := r.LookupTXT(ctx, c.Host)
			switch {
			case err != nil && !notFound(err):
				c.Status, c.Fix = Unknown, "DNS could not be read just now; check again in a minute."
			case slices.Contains(got, rec.Value):
				c.Found, c.Status = got, OK
			case len(got) == 0:
				c.Status, c.Fix = Missing, "Add a TXT record named "+c.Host+" with the value shown."
			default:
				c.Found, c.Status, c.Fix = got, Wrong, "The TXT record "+c.Host+" has another value; replace it with the value shown."
			}
		}
		add(c)
	}
	add(spf(ctx, r, domain))
	add(dmarc(ctx, r, domain))
	return rep
}

func txtWith(ctx context.Context, r Resolver, host, prefix string) ([]string, error) {
	got, err := r.LookupTXT(ctx, host)
	if err != nil && !notFound(err) {
		return nil, err
	}
	var out []string
	for _, t := range got {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(t)), prefix) {
			out = append(out, t)
		}
	}
	return out, nil
}

// spf: at most one v=spf1 record (two make every check fail); none is a
// warning, since the provider's own return path passes SPF and DKIM
// carries DMARC.
func spf(ctx context.Context, r Resolver, domain string) Check {
	c := Check{Name: "spf", Type: "TXT", Host: domain, Want: "v=spf1 … ~all"}
	got, err := txtWith(ctx, r, domain, "v=spf1")
	c.Found = got
	switch {
	case err != nil:
		c.Status, c.Fix = Unknown, "DNS could not be read just now; check again in a minute."
	case len(got) == 0:
		c.Status, c.Fix = Warn, "No SPF record: mail still passes through the provider, but adding \"v=spf1 ~all\" (with your other senders' includes) tells servers who may send for "+domain+"."
	case len(got) > 1:
		c.Status, c.Fix, c.Blocker = Wrong, "There are "+strconv.Itoa(len(got))+" SPF records; servers then fail them all. Merge them into one TXT record starting v=spf1.", true
	case strings.Contains(got[0], "+all"):
		c.Status, c.Fix = Wrong, "The SPF record ends in +all, which lets anyone send as "+domain+"; end it with ~all or -all."
		c.Blocker = true
	default:
		c.Status = OK
	}
	return c
}

// dmarc: Gmail and Yahoo refuse bulk mail from a domain without one;
// p=none is enough to start.
func dmarc(ctx context.Context, r Resolver, domain string) Check {
	host := "_dmarc." + domain
	c := Check{Name: "dmarc", Type: "TXT", Host: host, Want: "v=DMARC1; p=none; rua=mailto:dmarc@" + domain, Blocker: true}
	got, err := txtWith(ctx, r, host, "v=dmarc1")
	c.Found = got
	switch {
	case err != nil:
		c.Status, c.Fix = Unknown, "DNS could not be read just now; check again in a minute."
	case len(got) == 0:
		c.Status, c.Fix = Missing, "Add a TXT record named "+host+" with the value \"v=DMARC1; p=none; rua=mailto:dmarc@"+domain+"\": Gmail and Yahoo refuse bulk mail without one."
	case len(got) > 1:
		c.Status, c.Fix = Wrong, "There are "+strconv.Itoa(len(got))+" DMARC records; keep one."
	default:
		c.Status = OK
		if p := tag(got[0], "p"); p == "" {
			c.Status, c.Fix = Wrong, "The DMARC record has no p= policy; add p=none to start."
		} else if p == "none" {
			c.Status, c.Fix = Warn, "DMARC is p=none, which only reports. Once the reports show only your own senders, move to p=quarantine."
		}
	}
	return c
}

func tag(rec, name string) string {
	for _, part := range strings.Split(rec, ";") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if ok && strings.EqualFold(strings.TrimSpace(k), name) {
			return strings.ToLower(strings.TrimSpace(v))
		}
	}
	return ""
}
