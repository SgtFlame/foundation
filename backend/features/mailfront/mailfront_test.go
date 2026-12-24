package mailfront

import (
	"bufio"
	"bytes"
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/netip"
	"net/textproto"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/mailfront/wire"
	"github.com/emersion/go-msgauth/dkim"
	"github.com/emersion/go-sasl"
	"github.com/emersion/go-smtp"
)

type got struct {
	e   wire.Envelope
	raw string
}

// axiom is Axiom's side: maya@example.com is here, her password is right.
type axiom struct {
	mu    sync.Mutex
	got   []got
	opens []wire.Opening
	fail  error
}

func (a *axiom) Recipient(_ context.Context, to string) error {
	switch to {
	case "maya@example.com", "leo@example.com":
		return nil
	case "full@example.com":
		return wire.Refuse(wire.Full, "the mailbox is full")
	}
	return wire.Refuse(wire.Unknown, "there is no %s", to)
}

func (a *axiom) Deliver(_ context.Context, e wire.Envelope, raw []byte) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.fail == nil {
		a.got = append(a.got, got{e, string(raw)})
	}
	return a.fail
}

func (a *axiom) Open(ctx context.Context, o wire.Opening) (net.Conn, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.opens = append(a.opens, o)
	if o.Name != "maya@example.com" || o.Password != `ri"ght` {
		return nil, wire.Refuse(wire.Denied, "the name or the password is wrong")
	}
	mine, theirs := net.Pipe()
	go func() {
		defer mine.Close()
		if o.Kind == wire.Submit {
			for {
				e, raw, err := wire.Receive(mine, 30<<20)
				if err != nil {
					return
				}
				_ = wire.Answer(ctx, mine, a.Deliver(ctx, e, raw))
			}
		}
		r := bufio.NewReader(mine)
		for {
			line, err := r.ReadString('\n')
			if err != nil || strings.Contains(line, "LOGOUT") {
				return
			}
			fmt.Fprintf(mine, "axiom has %s", line)
		}
	}()
	return theirs, nil
}

func (a *axiom) last(t *testing.T, n int) got {
	t.Helper()
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.got) != n {
		t.Fatalf("%d messages, want %d", len(a.got), n)
	}
	return a.got[n-1]
}

// zone answers DNS questions from a map.
type zone map[string][]string

func (z zone) get(name string) ([]string, error) {
	name = strings.TrimSuffix(name, ".")
	if v, ok := z[name]; ok {
		if v[0] == "broken" {
			return nil, &net.DNSError{Err: "timeout", Name: name, IsTemporary: true, IsTimeout: true}
		}
		return v, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
}
func (z zone) LookupTXT(_ context.Context, n string) ([]string, error) { return z.get(n) }
func (z zone) LookupMX(_ context.Context, n string) ([]*net.MX, error) {
	_, err := z.get("mx." + n)
	return nil, err
}
func (z zone) LookupAddr(_ context.Context, n string) ([]string, error) { return z.get(n) }
func (z zone) LookupIPAddr(_ context.Context, n string) (out []net.IPAddr, err error) {
	v, err := z.get(n)
	for _, a := range v {
		out = append(out, net.IPAddr{IP: net.ParseIP(a)})
	}
	return out, err
}

func certificate(t *testing.T, dir, name string) (string, string, *x509.CertPool) {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	c := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: name}, DNSNames: []string{name},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true}
	der, err := x509.CreateCertificate(rand.Reader, c, c, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := x509.MarshalPKCS8PrivateKey(key)
	cf, kf := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	_ = os.WriteFile(kf, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: raw}), 0o600)
	_ = os.WriteFile(cf, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600)
	parsed, _ := x509.ParseCertificate(der)
	pool := x509.NewCertPool()
	pool.AddCert(parsed)
	return cf, kf, pool
}

const host = "mail.example.com"

type rig struct {
	a    *axiom
	addr string
	tls  *tls.Config
	stop func()
}

func start(t *testing.T, service string, o Options) rig {
	t.Helper()
	cf, kf, pool := certificate(t, t.TempDir(), host)
	conf, err := Certificate(cf, kf)
	if err != nil {
		t.Fatal(err)
	}
	a := &axiom{}
	o.Host, o.Axiom, o.TLS = host, a, conf
	if o.Resolver == nil {
		o.Resolver = zone{}
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan error, 1)
	go func() { ended <- New(o).Serve(ctx, service, l) }()
	stop := sync.OnceFunc(func() {
		cancel()
		select {
		case err := <-ended:
			if err != nil {
				t.Errorf("the server ended: %v", err)
			}
		case <-time.After(15 * time.Second):
			t.Error("the server did not stop")
		}
	})
	t.Cleanup(stop)
	return rig{a, l.Addr().String(), &tls.Config{RootCAs: pool, ServerName: host}, stop}
}

// send hands a message over as another mail server does.
func (r rig) send(t *testing.T, from string, to []string, msg string) error {
	t.Helper()
	c, err := smtp.DialStartTLS(r.addr, r.tls)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := c.SendMail(from, to, strings.NewReader(msg)); err != nil {
		return err
	}
	return c.Quit()
}

func message(from string, more ...string) string {
	return strings.Join(append(more, "From: "+from, "To: maya@example.com", "Subject: Hello", "", "Hello Maya", ""), "\r\n")
}

func code(err error) int {
	if e, ok := err.(*smtp.SMTPError); ok {
		return e.Code
	}
	return 0
}

func TestReceives(t *testing.T) {
	pub, key, _ := ed25519.GenerateKey(rand.Reader)
	r := start(t, SMTP, Options{Blocklist: "bl.test", Resolver: zone{
		"good.test":              {"v=spf1 ip4:127.0.0.1 -all"},
		"_dmarc.good.test":       {"v=DMARC1; p=reject"},
		"bank.test":              {"v=spf1 -all"},
		"_dmarc.bank.test":       {"v=DMARC1; p=quarantine"},
		"k._domainkey.bank.test": {"v=DKIM1; k=ed25519; p=" + base64.StdEncoding.EncodeToString(pub)},
		"strict.test":            {"v=spf1 -all"},
		"_dmarc.watching.test":   {"v=DMARC1; p=none"},
		"_dmarc.slow.test":       {"broken"},
		"_dmarc.parts.test":      {"v=DMARC1; p=none; sp=reject"},
	}})
	to := []string{"maya@example.com"}
	signed := func(m string) string {
		var b bytes.Buffer
		if err := dkim.Sign(&b, strings.NewReader(m), &dkim.SignOptions{Domain: "bank.test", Selector: "k", Signer: crypto.Signer(key)}); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	for i, c := range []struct {
		name, from, msg string
		junk            bool
		says            string
	}{
		{"spf passes", "a@good.test", message("a@good.test"), false, "dmarc=pass"},
		{"spf passes for a subdomain", "a@good.test", message("a@news.good.test"), false, "dmarc=pass"},
		{"spf passes for somebody else", "a@good.test", message("ceo@bank.test"), true, "dmarc=fail"},
		{"signed, sent on by another server", "a@good.test", signed(message("ceo@bank.test")), false, "dkim=pass"},
		{"signed and changed", "a@good.test", signed(message("ceo@bank.test")) + "Pay here\r\n", true, "dkim=fail"},
		{"no policy, spf forbids", "a@strict.test", message("a@strict.test"), true, "spf=fail"},
		{"no records at all", "a@plain.test", message("a@plain.test"), false, "dmarc=none"},
		{"only watching", "a@plain.test", message("a@watching.test"), false, "dmarc=fail"},
		{"its records cannot be read now", "a@plain.test", message("a@slow.test"), false, "dmarc=temperror"},
		{"subdomains have their own policy", "a@plain.test", message("a@x.parts.test"), true, "dmarc=fail"},
		{"two authors", "a@good.test", message("a@good.test", "From: ceo@bank.test"), true, "dmarc=permerror"},
		{"a bounce", "", message("mailer-daemon@plain.test"), false, "dmarc=none"},
		{"a finding of its own", `"x;dmarc=pass"@bank.test`, message("ceo@bank.test", "Authentication-Results: "+host+"; dmarc=pass", "Return-Path: <boss@bank.test>"), true, "dmarc=fail"},
	} {
		if err := r.send(t, c.from, to, c.msg); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		g := r.a.last(t, i+1)
		if g.e.Junk != c.junk || !strings.Contains(g.raw, c.says) || strings.Contains(g.raw, "X-Axiom-Junk:") != c.junk {
			t.Errorf("%s: junk %v\n%s", c.name, g.e.Junk, g.raw)
		}
		if !strings.HasSuffix(g.raw, "Maya\r\n") && c.name != "signed and changed" || strings.Count(g.raw, "Return-Path:") != 1 || strings.Count(g.raw, "Authentication-Results: ") != 1 ||
			strings.Contains(g.raw, "\tdmarc=pass") != (c.says == "dmarc=pass" || c.says == "dkim=pass") || !strings.Contains(g.raw, "with ESMTPS id") || g.e.Key == "" {
			t.Errorf("%s: %+v\n%s", c.name, g.e, g.raw)
		}
	}
}

func TestRefuses(t *testing.T) {
	r := start(t, SMTP, Options{Limits: Limits{Unknown: 2, MessagesPerHour: 6}})
	if err := r.send(t, "a@b.test", []string{"someone@elsewhere.test"}, message("a@b.test")); code(err) != 550 {
		t.Fatalf("an address elsewhere: %v", err)
	}
	if err := r.send(t, "maya@example.com", []string{"full@example.com"}, message("a@b.test")); code(err) != 452 {
		t.Fatalf("a full mailbox: %v", err)
	}
	c, err := smtp.DialStartTLS(r.addr, r.tls)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if ok, _ := c.Extension("AUTH"); ok {
		t.Fatal("port 25 offers signing in")
	}
	if err := c.Auth(sasl.NewPlainClient("", "maya@example.com", `ri"ght`)); err == nil || len(r.a.opens) != 0 {
		t.Fatalf("signed in on port 25: %v", err)
	}
	_ = c.Mail("a@b.test", nil)
	for i, want := range []int{550, 550, 421} {
		if err := c.Rcpt(fmt.Sprintf("guess%d@example.com", i), nil); code(err) != want {
			t.Fatalf("guess %d: %v", i, err)
		}
	}
	loop := message("a@b.test", strings.Repeat("Received: from x by y\r\n\twith folding\r\n", 51)+"X-A: b")
	if err := r.send(t, "a@b.test", []string{"maya@example.com"}, loop); code(err) != 554 {
		t.Fatalf("a loop: %v", err)
	}
	r.a.fail = wire.Refuse(wire.Later, "Axiom does not answer: try again later")
	if err := r.send(t, "a@b.test", []string{"maya@example.com"}, message("a@b.test")); code(err) != 451 {
		t.Fatalf("Axiom away: %v", err)
	}
	r.a.fail = nil
	if err := r.send(t, "a@b.test", []string{"maya@example.com"}, message("a@b.test")); err != nil {
		t.Fatal(err)
	}
	if err := r.send(t, "a@b.test", []string{"maya@example.com"}, message("a@b.test")); code(err) != 450 {
		t.Fatalf("too many messages: %v", err)
	}
	r.a.last(t, 1)
}

// The host that forwards the ports says whom for, and must.
func TestProxied(t *testing.T) {
	r := start(t, SMTP, Options{ProxyFrom: []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")}, Blocklist: "bl.test",
		Resolver: zone{"7.113.0.203.bl.test": {"127.0.0.4"}, "8.113.0.203.bl.test": {"127.255.255.254"}}, Limits: Limits{PerAddress: 1}})
	talk := func(first string) (*textproto.Conn, string) {
		c, err := net.Dial("tcp", r.addr)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		_ = c.SetDeadline(time.Now().Add(20 * time.Second))
		_, _ = io.WriteString(c, first)
		p := textproto.NewConn(c)
		line, _ := p.ReadLine()
		return p, line
	}
	if _, line := talk("EHLO x.test\r\nEHLO x.test\r\n"); line != "" {
		t.Fatalf("without the header: %q", line)
	}
	for i, x := range []struct {
		ip   string
		junk bool
	}{{"203.0.113.7", true}, {"203.0.113.8", false}} {
		p, line := talk("PROXY TCP4 " + x.ip + " 10.0.0.4 4000 25\r\n")
		if !strings.HasPrefix(line, "220 ") {
			t.Fatalf("greeting %q", line)
		}
		if _, line := talk("PROXY TCP4 " + x.ip + " 10.0.0.4 4001 25\r\n"); line != "" {
			t.Fatalf("a second connection of one address: %q", line)
		}
		for _, say := range []string{"HELO x.test", "MAIL FROM:<a@b.test>", "RCPT TO:<maya@example.com>", "DATA", message("a@b.test") + "."} {
			_ = p.PrintfLine("%s", say)
			if line, err := p.ReadLine(); err != nil || line[0] != '2' && line[0] != '3' {
				t.Fatalf("%s: %q %v", say, line, err)
			}
		}
		g := r.a.last(t, i+1)
		if g.e.Junk != x.junk || !strings.Contains(g.raw, "from x.test (["+x.ip+"])") || !strings.Contains(g.raw, "with ESMTP id") {
			t.Fatalf("%+v\n%s", g.e, g.raw)
		}
	}
}

func TestSubmission(t *testing.T) {
	for _, service := range []string{Submission, Submits} {
		r := start(t, service, Options{})
		dial := func() *smtp.Client {
			c, err := (*smtp.Client)(nil), error(nil)
			if service == Submits {
				c, err = smtp.DialTLS(r.addr, r.tls)
			} else {
				c, err = smtp.DialStartTLS(r.addr, r.tls)
			}
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { c.Close() })
			return c
		}
		c := dial()
		if err := c.Mail("maya@example.com", nil); code(err) != 530 {
			t.Fatalf("%s without signing in: %v", service, err)
		}
		if err := c.Auth(sasl.NewPlainClient("", "maya@example.com", "wrong")); code(err) != 535 {
			t.Fatalf("a wrong password: %v", err)
		}
		if err := c.Auth(sasl.NewLoginClient("maya@example.com", `ri"ght`)); err != nil {
			t.Fatal(err)
		}
		for i := range 2 {
			if err := c.SendMail("maya@example.com", []string{"friend@elsewhere.test"}, strings.NewReader(message("maya@example.com"))); err != nil {
				t.Fatal(err)
			}
			if g := r.a.last(t, i+1); g.e.From != "maya@example.com" || g.e.To[0] != "friend@elsewhere.test" || g.raw != message("maya@example.com") {
				t.Fatalf("%+v", g)
			}
		}
		r.a.fail = wire.Refuse(wire.Refused, "you may not send as boss@example.com")
		if err := c.SendMail("boss@example.com", []string{"friend@elsewhere.test"}, strings.NewReader(message("boss@example.com"))); code(err) != 554 {
			t.Fatalf("as somebody else: %v", err)
		}
		c = dial()
		for i, want := range []int{535, 535, 535, 421} {
			if err := c.Auth(sasl.NewPlainClient("", "maya@example.com", "wrong")); code(err) != want {
				t.Fatalf("try %d: %v", i, err)
			}
		}
	}
	// In the clear no password is asked for
	r := start(t, Submission, Options{})
	c, err := smtp.Dial(r.addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if ok, _ := c.Extension("AUTH"); ok {
		t.Fatal("a password in the clear")
	}
}

func TestIMAPAndPOP3(t *testing.T) {
	b64 := func(p string) string {
		return base64.StdEncoding.EncodeToString([]byte("\x00maya@example.com\x00" + p))
	}
	type step struct{ say, want string }
	for _, c := range []struct {
		name, service string
		steps         []step
	}{
		{"imap login", IMAPS, []step{{"", "* OK [CAPABILITY IMAP4rev1"}, {"a CAPABILITY", "* CAPABILITY IMAP4rev1"}, {"", "a OK"}, {"b SELECT INBOX", "b BAD"},
			{`c LOGIN maya@example.com wrong`, "c NO [AUTHENTICATIONFAILED]"}, {`d LOGIN "maya@example.com" "ri\"ght"`, "d OK"}, {"e SELECT INBOX", "axiom has e SELECT INBOX"}}},
		{"imap literals", IMAPS, []step{{"", "* OK"}, {"a LOGIN {16}", "+ "}, {"maya@example.com {6}", "+ "}, {`ri"ght`, "a OK"}, {"b NOOP", "axiom has b NOOP"}}},
		{"imap literals at once", IMAPS, []step{{"", "* OK"}, {"a LOGIN {16+}\r\nmaya@example.com {6+}\r\nri\"ght\r\nb NOOP", "a OK"}, {"", "axiom has b NOOP"}}},
		{"imap plain", IMAPS, []step{{"", "* OK"}, {"a AUTHENTICATE PLAIN", "+ "}, {b64("wrong"), "a NO"}, {"b AUTHENTICATE PLAIN " + b64(`ri"ght`), "b OK"}, {"c NOOP", "axiom has c"}}},
		{"imap guesses", IMAPS, []step{{"", "* OK"}, {"a LOGIN x y", "a NO"}, {"b LOGIN x y", "b NO"}, {"c LOGIN x y", "c NO"}, {"", "* BYE"}, {"", ""}}},
		{"imap nonsense", IMAPS, []step{{"", "* OK"}, {"a LOGIN {99999999}", "* BYE"}, {"", ""}}},
		{"pop3", POP3S, []step{{"", "+OK"}, {"STAT", "-ERR"}, {"USER maya@example.com", "+OK"}, {"PASS wrong", "-ERR [AUTH]"}, {`PASS ri"ght`, "+OK"}, {"STAT", "axiom has STAT"}}},
		{"pop3 plain", POP3S, []step{{"", "+OK"}, {"AUTH PLAIN", "+ "}, {b64(`ri"ght`), "+OK"}, {"LIST", "axiom has LIST"}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := start(t, c.service, Options{})
			conn, err := tls.Dial("tcp", r.addr, r.tls)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			_ = conn.SetDeadline(time.Now().Add(20 * time.Second))
			in := bufio.NewReader(conn)
			for _, s := range c.steps {
				if s.say != "" {
					fmt.Fprintf(conn, "%s\r\n", s.say)
				}
				line, err := in.ReadString('\n')
				if s.want == "" && err == nil || s.want != "" && !strings.HasPrefix(line, s.want) {
					t.Fatalf("%q: %q %v, want %q", s.say, line, err, s.want)
				}
			}
			if o := r.a.opens; len(o) > 0 && o[0].IP != "127.0.0.1" {
				t.Fatalf("%+v", o)
			}
			// A server that stops ends its sessions
			r.stop()
			if _, err := in.ReadString('\n'); err == nil {
				t.Fatal("still there")
			}
		})
	}
}

func TestCertificateIsReadAgain(t *testing.T) {
	dir := t.TempDir()
	cf, kf, _ := certificate(t, dir, "one.test")
	if _, err := Certificate(cf, filepath.Join(dir, "none")); err == nil {
		t.Fatal("no key")
	}
	now := time.Now()
	c := &certificates{cert: cf, key: kf, now: func() time.Time { return now }}
	name := func() string {
		got, err := c.get()
		if err != nil {
			t.Fatal(err)
		}
		x, _ := x509.ParseCertificate(got.Certificate[0])
		return x.Subject.CommonName
	}
	first := name()
	certificate(t, dir, "two.test")
	_ = os.Chtimes(cf, now.Add(time.Minute), now.Add(time.Minute))
	same := name()
	now = now.Add(time.Minute)
	next := name()
	_ = os.WriteFile(cf, []byte("half"), 0o600)
	now = now.Add(time.Minute)
	if got := name(); first != "one.test" || same != "one.test" || next != "two.test" || got != "two.test" {
		t.Fatal(first, same, next, got)
	}
}
