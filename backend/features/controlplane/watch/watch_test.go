package watch

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type sent struct{ to, subject, body string }

// host is a host whose containers, commands and clock the test sets.
type host struct {
	*Watcher
	now     time.Time
	stopped map[string]bool
	broken  map[string]string // a command's last word → what it says
	refuse  error
	mu      sync.Mutex
	mails   []sent
}

func newHost(t *testing.T, checks ...Check) *host {
	dir := t.TempDir()
	h := &host{now: time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC), stopped: map[string]bool{}, broken: map[string]string{}}
	h.Watcher = h.on(filepath.Join(dir, "watch.json"), Config{Name: "axiom.example.com", QuietFile: filepath.Join(dir, "quiet"), Checks: checks})
	h.SetContacts([]Contact{{ID: "main", Email: "one@example.com", Enabled: true}, {ID: "backup", Email: "two@example.com", Enabled: true}})
	return h
}

func (h *host) on(file string, c Config) *Watcher {
	return &Watcher{Config: c, File: file,
		Now: func() time.Time { return h.now }, Up: func() time.Duration { return time.Hour },
		Running: func(_ context.Context, c string) (bool, error) { return !h.stopped[c], nil },
		Exec: func(_ context.Context, name string, args ...string) (string, error) {
			if strings.Contains(strings.Join(args, " "), "journalctl") {
				return "12:00 started\n12:01 GET /r/secret-token gone\n", nil
			}
			if out, bad := h.broken[args[len(args)-1]]; bad {
				return "\n" + out + "\n", errors.New("exit status 1")
			}
			return "", nil
		},
		Send: func(_ context.Context, to, subject, body string, _ time.Time) error {
			h.mu.Lock()
			defer h.mu.Unlock()
			if h.refuse != nil {
				return h.refuse
			}
			h.mails = append(h.mails, sent{to, subject, body})
			return nil
		}}
}

// pass is d going by, looked at every 30 seconds.
func (h *host) pass(d time.Duration) {
	for end := h.now.Add(d); h.now.Before(end); {
		h.now = h.now.Add(30 * time.Second)
		h.Look(context.Background())
		h.tests(context.Background())
		h.post(context.Background())
	}
}

func (h *host) subjects() string {
	var out []string
	for _, m := range h.mails {
		out = append(out, m.to[:3]+" "+m.subject)
	}
	h.mails = nil
	return strings.Join(out, "; ")
}

var two = []Check{
	{ID: "nats", Title: "NATS", Container: "nats", Command: []string{"nats-ok"}, Logs: &Logs{Container: "nats", Unit: "nats-server"}, Help: "sudo lxc restart nats"},
	{ID: "postgres", Title: "PostgreSQL", Container: "postgres", Command: []string{"pg_isready"}},
}

// One message to everyone when something is down two minutes, with all that
// is down by then, and one when all of it works again.
func TestOutage(t *testing.T) {
	h := newHost(t, two...)
	h.pass(5 * time.Minute)
	h.stopped["nats"] = true
	h.pass(time.Minute)
	h.broken["pg_isready"] = "no response"
	h.pass(time.Minute)
	if got := h.subjects(); got != "" {
		t.Fatalf("told too soon: %s", got)
	}
	h.pass(30 * time.Second)
	if len(h.mails) != 2 {
		t.Fatalf("%+v", h.mails)
	}
	body := h.mails[0].body
	for _, want := range []string{"the container nats is not running", "no response", "2026-12-22 12:05 UTC", "2 minutes ago", "sudo lxc restart nats", "12:00 started", "GET /r/… gone"} {
		if !strings.Contains(body, want) {
			t.Errorf("no %q in:\n%s", want, body)
		}
	}
	if got := h.subjects(); strings.Count(got, "[axiom.example.com] Down: NATS, PostgreSQL") != 2 {
		t.Errorf("%s", got)
	}
	h.pass(10 * time.Minute)
	delete(h.stopped, "nats")
	h.pass(10 * time.Minute)
	if got := h.subjects(); got != "" {
		t.Errorf("told again, or before all works: %s", got)
	}
	delete(h.broken, "pg_isready")
	h.pass(time.Minute)
	h.broken["pg_isready"] = "no response" // not for good yet
	h.pass(time.Minute)
	delete(h.broken, "pg_isready")
	h.pass(3 * time.Minute)
	if got := h.subjects(); strings.Count(got, "Working again: NATS, PostgreSQL") != 2 || strings.Contains(got, "Down") {
		t.Errorf("%s", got)
	}
	h.stopped["nats"] = true
	h.pass(90 * time.Second)
	delete(h.stopped, "nats")
	h.pass(5 * time.Minute)
	if got := h.subjects(); got != "" {
		t.Errorf("a short failure was told: %s", got)
	}
}

// What is restarted on purpose is not told, unless it stays down; a file
// left behind does not silence anything, and a boot has its time.
func TestQuiet(t *testing.T) {
	h := newHost(t, two...)
	quiet := func(until time.Time) {
		if err := os.WriteFile(h.Config.QuietFile, []byte(strconv.FormatInt(until.Unix(), 10)+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	quiet(h.now.Add(10 * time.Minute))
	h.stopped["nats"] = true
	h.pass(11 * time.Minute)
	if got := h.subjects(); got != "" {
		t.Fatalf("told in a quiet time: %s", got)
	}
	h.pass(time.Minute)
	if len(h.mails) != 2 {
		t.Fatalf("not told after it: %+v", h.mails)
	}
	h = newHost(t, two...)
	quiet(h.now.Add(48 * time.Hour))
	h.stopped["nats"] = true
	h.pass(3 * time.Minute)
	if len(h.mails) != 2 {
		t.Error("a wrong quiet time silenced it")
	}
	h = newHost(t, two...)
	h.stopped["nats"] = true
	booted := h.now
	h.Up = func() time.Duration { return h.now.Sub(booted) }
	h.pass(7 * time.Minute)
	if got := h.subjects(); got != "" {
		t.Errorf("told while the machine starts: %s", got)
	}
}

// Six messages an hour; an outage told before a restart is not told again,
// but that it is over is.
func TestCapAndRestart(t *testing.T) {
	h := newHost(t, two...)
	for i := 0; i < 5; i++ {
		h.stopped["nats"] = true
		h.pass(3 * time.Minute)
		delete(h.stopped, "nats")
		h.pass(3 * time.Minute)
	}
	if len(h.mails) != 12 {
		t.Fatalf("%d mails in half an hour, not 6 to each", len(h.mails))
	}
	h.stopped["nats"] = true
	h.pass(time.Hour)
	if n := len(h.mails); n != 14 || !strings.Contains(h.mails[12].body, "this one waited") {
		t.Fatalf("%d mails", n)
	}
	h.mails = nil
	h.pass(time.Hour)
	h.Watcher = h.on(h.File, h.Config)
	h.pass(10 * time.Minute)
	if got := h.subjects(); got != "" {
		t.Errorf("told again after a restart: %s", got)
	}
	delete(h.stopped, "nats")
	h.pass(3 * time.Minute)
	if got := h.subjects(); strings.Count(got, "Working again") != 2 {
		t.Errorf("after a restart: %s", got)
	}
}

// What cannot be sent waits, and goes to the address a contact has by
// then; the last people told stay told; a test is sent once per ask.
func TestContacts(t *testing.T) {
	h := newHost(t, two...)
	h.refuse = errors.New("no mail server is set up on this host yet")
	h.stopped["nats"] = true
	h.pass(5 * time.Minute)
	if r := h.Report(); r["waiting"] != 2 || r["problem"] != h.refuse.Error() || len(r["failing"].([]map[string]any)) != 1 {
		t.Errorf("%+v", r)
	}
	h.refuse = nil
	h.SetContacts([]Contact{{ID: "main", Email: "new@example.com", Enabled: true}, {ID: "backup", Email: "two@example.com"}})
	h.pass(time.Minute)
	if got := h.subjects(); !strings.Contains(got, "new [axiom.example.com] Down") {
		t.Errorf("%s", got)
	}
	h.SetContacts(nil)
	delete(h.stopped, "nats")
	h.pass(3 * time.Minute)
	if got := h.subjects(); got != "new [axiom.example.com] Working again: NATS" {
		t.Errorf("with nobody left: %s", got)
	}
	ask := []Contact{{ID: "main", Email: "new@example.com", TestAsked: "2026-12-22T13:00:00Z", Enabled: true}}
	h.SetContacts(ask)
	h.pass(5 * time.Minute)
	if got := h.subjects(); got != "new [axiom.example.com] Test" {
		t.Errorf("%s", got)
	}
	if r := h.Report()["tests"].(map[string]Test)["main"]; r.Asked != "2026-12-22T13:00:00Z" || r.SentAt.IsZero() || r.Error != "" {
		t.Errorf("%+v", r)
	}
	if raw, err := os.ReadFile(h.File); err != nil || !json.Valid(raw) {
		t.Errorf("%v", err)
	}
}

func TestChecks(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	state, sealed := "ready", false
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/bootstrap/status", func(w http.ResponseWriter, r *http.Request) { fmt.Fprintf(w, `{"state":%q}`, state) })
	mux.HandleFunc("/v1/sys/seal-status", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"initialized":true,"sealed":%v}`, sealed)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	via := srv.Listener.Addr().String()
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	defer l.Close()
	banner := "INFO {}\r\n"
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			fmt.Fprint(c, banner)
			c.Close()
		}
	}()
	dir := t.TempDir()
	h := newHost(t)
	h.Space = func(string) (uint64, uint64, error) { return 100e9, 8e9, nil }
	backup := filepath.Join(dir, "last.json")
	kept := func(s string) { _ = os.WriteFile(backup, []byte(s), 0o600) }
	want := func(k Check, told bool, msg string) {
		t.Helper()
		err := h.look(ctx, k, told)
		if (msg == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), msg)) {
			t.Errorf("%+v: %v, not %q", k, err, msg)
		}
	}
	r := Check{Ready: "http://axiom.example.com/api/v1/bootstrap/status", Via: via}
	want(r, false, "")
	state = "sealed"
	want(r, false, `says "sealed"`)
	v := Check{Vault: srv.URL}
	want(v, false, "")
	sealed = true
	want(v, false, "Vault is sealed")
	want(Check{Vault: "http://127.0.0.1:1"}, false, "does not answer")
	n := Check{Nats: l.Addr().String()}
	want(n, false, "")
	want(Check{Nats: via}, false, "not NATS")
	want(Check{Nats: "127.0.0.1:1"}, false, "does not answer")
	want(Check{Disk: "/", Over: 93}, false, "")
	want(Check{Disk: "/", Over: 91}, false, "92% full, 8.0 GB are free")
	want(Check{Disk: "/", Over: 93}, true, "92% full")
	b := Check{Backup: backup, Hours: 12}
	want(b, false, "")
	kept(`{"ok":true,"lastGoodAt":"` + h.now.Add(-time.Hour).Format(time.RFC3339) + `"}`)
	want(b, false, "")
	kept(`{"ok":false,"error":"no space","lastGoodAt":"` + h.now.Add(-20*time.Hour).Format(time.RFC3339) + `"}`)
	want(b, false, "20 hours old; the last one failed: no space")
	kept(`{"ok":true,"warnHours":36,"lastGoodAt":"` + h.now.Add(-20*time.Hour).Format(time.RFC3339) + `"}`)
	want(b, false, "") // nightly backups (forge 23d-7c)
	kept(`{"ok":true,"warnHours":6,"lastGoodAt":"` + h.now.Add(-8*time.Hour).Format(time.RFC3339) + `"}`)
	want(b, false, "8 hours old")

	file := filepath.Join(dir, "conf.json")
	for conf, ok := range map[string]bool{
		`{"checks":[{"id":"a","title":"A","container":"a","command":["x"]},{"id":"b","title":"B","nats":"b:1"}]}`: true,
		`{"checks":[{"id":"a","title":"A"}]}`:                                              false,
		`{"checks":[{"id":"a","title":"A","nats":"x","vault":"y"}]}`:                       false,
		`{"checks":[{"id":"a","title":"A","nats":"x"},{"id":"a","title":"B","nats":"y"}]}`: false,
	} {
		_ = os.WriteFile(file, []byte(conf), 0o600)
		if _, err := LoadConfig(file); (err == nil) != ok {
			t.Errorf("%s: %v", conf, err)
		}
	}
}

// smtpd is a mail server that offers the given ways to sign in over
// STARTTLS and keeps what it is told.
func smtpd(t *testing.T, ways string) (Mail, func() string) {
	ts := httptest.NewUnstartedServer(nil)
	ts.StartTLS()
	cert := ts.TLS.Certificates[0]
	roots := x509.NewCertPool()
	roots.AddCert(ts.Certificate())
	ts.Close()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	var mu sync.Mutex
	var heard strings.Builder
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		r := bufio.NewReader(c)
		fmt.Fprint(c, "220 hi\r\n")
		secure, data := false, false
		for {
			s, err := r.ReadString('\n')
			if err != nil {
				return
			}
			s = strings.TrimRight(s, "\r\n")
			mu.Lock()
			heard.WriteString(s + "\n")
			mu.Unlock()
			switch {
			case data && s != ".":
			case data:
				data = false
				fmt.Fprint(c, "250 kept\r\n")
			case strings.HasPrefix(s, "EHLO") && !secure:
				fmt.Fprint(c, "250-hi\r\n250 STARTTLS\r\n")
			case strings.HasPrefix(s, "EHLO"):
				fmt.Fprint(c, "250-hi\r\n250 AUTH "+ways+"\r\n")
			case s == "STARTTLS":
				fmt.Fprint(c, "220 go\r\n")
				tc := tls.Server(c, &tls.Config{Certificates: []tls.Certificate{cert}})
				c, r, secure = tc, bufio.NewReader(tc), true
			case s == "AUTH LOGIN":
				fmt.Fprint(c, "334 "+base64.StdEncoding.EncodeToString([]byte("Username:"))+"\r\n")
				u, _ := r.ReadString('\n')
				fmt.Fprint(c, "334 "+base64.StdEncoding.EncodeToString([]byte("Password:"))+"\r\n")
				p, _ := r.ReadString('\n')
				du, _ := base64.StdEncoding.DecodeString(strings.TrimSpace(u))
				dp, _ := base64.StdEncoding.DecodeString(strings.TrimSpace(p))
				mu.Lock()
				heard.WriteString("login " + string(du) + " " + string(dp) + "\n")
				mu.Unlock()
				fmt.Fprint(c, "235 in\r\n")
			case strings.HasPrefix(s, "AUTH PLAIN"):
				if !strings.HasSuffix(s, base64.StdEncoding.EncodeToString([]byte("\x00me\x00pass word"))) {
					fmt.Fprint(c, "535 no\r\n")
					continue
				}
				fmt.Fprint(c, "235 in\r\n")
			case s == "DATA":
				data = true
				fmt.Fprint(c, "354 go\r\n")
			default:
				fmt.Fprint(c, "250 ok\r\n")
			}
		}
	}()
	return Mail{Host: "127.0.0.1", Port: l.Addr().(*net.TCPAddr).Port, Username: "me", Password: "pass word", From: "Axiom <alerts@example.com>", roots: roots},
		func() string { mu.Lock(); defer mu.Unlock(); return heard.String() }
}

func TestMail(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, ways := range []string{"PLAIN LOGIN", "LOGIN"} {
		m, heard := smtpd(t, ways)
		if err := m.Send(ctx, "one@example.com", "[x] Down:\r\nBcc: evil@example.com", "Zażółć\n.\nend", time.Now()); err != nil {
			t.Fatalf("%s: %v", ways, err)
		}
		got := heard()
		for _, want := range []string{"MAIL FROM:<alerts@example.com>", "RCPT TO:<one@example.com>", "Subject: [x] Down: Bcc: evil@example.com", "Auto-Submitted: auto-generated", "Za=C5=BC", "\n..\n"} {
			if !strings.Contains(got, want) {
				t.Errorf("%s: no %q in:\n%s", ways, want, got)
			}
		}
		if ways == "LOGIN" && !strings.Contains(got, "login me pass word") {
			t.Errorf("no sign-in:\n%s", got)
		}
	}
	m, _ := smtpd(t, "PLAIN")
	m.Password = "wrong"
	if err := m.Send(ctx, "one@example.com", "s", "b", time.Now()); err == nil || strings.Contains(err.Error(), "wrong") || !strings.Contains(err.Error(), "refuses the user name") {
		t.Errorf("%v", err)
	}
	m, _ = smtpd(t, "PLAIN")
	m.roots = nil
	if err := m.Send(ctx, "one@example.com", "s", "b", time.Now()); err == nil {
		t.Error("it trusted an unknown certificate")
	}
}
