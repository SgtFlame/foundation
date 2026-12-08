package public_test

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"math/bits"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/forms"
	"github.com/SgtFlame/foundation/backend/features/forms/public"
)

var powRe = regexp.MustCompile(`data-pow="(\d+)"`)

// solve finds the challenge's solution as the page's script does.
func solve(stamp string, difficulty int) string {
	for n := 0; ; n++ {
		s := strconv.Itoa(n)
		sum := sha256.Sum256([]byte(stamp + ":" + s))
		z := 0
		for _, b := range sum {
			if b == 0 {
				z += 8
				continue
			}
			z += bits.LeadingZeros8(b)
			break
		}
		if z >= difficulty {
			return s
		}
	}
}

// page draws a form's page and returns its body, stamp and difficulty.
func (f *fixture) page(srv *httptest.Server, path string) (string, string, int) {
	f.t.Helper()
	res, err := http.Get(srv.URL + path)
	if err != nil {
		f.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	body := string(b)
	m := stampRe.FindStringSubmatch(body)
	if res.StatusCode != 200 || m == nil {
		f.t.Fatalf("GET %s: %d %s", path, res.StatusCode, body)
	}
	pow := 0
	if p := powRe.FindStringSubmatch(body); p != nil {
		pow, _ = strconv.Atoi(p[1])
	}
	return body, strings.ReplaceAll(m[1], "&#43;", "+"), pow
}

// from is a client whose requests come from the loopback address
// 127.0.0.<n>: another visitor for each n.
func from(n int) *http.Client {
	d := &net.Dialer{LocalAddr: &net.TCPAddr{IP: net.IPv4(127, 0, 0, byte(n))}}
	return &http.Client{
		Transport:     &http.Transport{DialContext: d.DialContext},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func send(t *testing.T, c *http.Client, srv *httptest.Server, path string, v url.Values) (int, string) {
	t.Helper()
	res, err := c.PostForm(srv.URL+path, v)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

func (f *fixture) formID(token string) string {
	for _, r := range f.all(forms.EntityForm) {
		if str(r, "token") == token {
			return str(r, "_id")
		}
	}
	f.t.Fatal("no form")
	return ""
}

// Under attack (the form's bucket for everyone runs low) pages carry a
// challenge that rises as the bucket empties; with the bucket dry a
// solved page still gets in while an unsolved one is refused, and a
// solution holds only for its own stamp.
func TestChallenge(t *testing.T) {
	f := setup(t)
	// two a burst for everyone, a tenth of one a second after
	f.extra = func(d *public.Deps) {
		d.Limits = public.Limits{PerForm: 0.2, PerVisitor: 100, MinFill: time.Millisecond}
	}
	token, ids := f.form("public")
	path := public.Path + token
	c := from(1)
	answer := func(stamp string) url.Values {
		return url.Values{"_stamp": {stamp}, ids["email"]: {fmt.Sprintf("p%d@ledgerly.test", f.n.Add(1))}}
	}
	for i := 0; i < 2; i++ {
		body, stamp, pow := f.page(f.srv, path)
		if pow != 0 || powRe.MatchString(body) {
			t.Fatalf("a challenge before any attack: %d", pow)
		}
		f.wait(10 * time.Millisecond)
		if code, body := send(t, c, f.srv, path, answer(stamp)); code != 200 {
			t.Fatalf("submission %d: %d %s", i, code, body)
		}
	}
	// the bucket is dry: the hardest challenge
	_, stamp, pow := f.page(f.srv, path)
	if pow != public.PowMax {
		t.Fatalf("difficulty %d, want %d", pow, public.PowMax)
	}
	_, other, _ := f.page(f.srv, path)
	f.wait(10 * time.Millisecond)
	if code, _ := send(t, c, f.srv, path, answer(stamp)); code != 429 {
		t.Fatalf("an unsolved page under attack: %d", code)
	}
	// another stamp's solution does not hold
	v := answer(stamp)
	v.Set(public.SolutionField, solve(other, pow))
	if !public.Solves(stamp, pow, v.Get(public.SolutionField)) {
		if code, _ := send(t, c, f.srv, path, v); code != 429 {
			t.Fatalf("a borrowed solution: %d", code)
		}
	}
	v.Set(public.SolutionField, solve(stamp, pow))
	if code, body := send(t, c, f.srv, path, v); code != 200 || !strings.Contains(body, "on the list") {
		t.Fatalf("a solved page: %d %s", code, body)
	}
	if n := len(f.all("contact")); n != 3 {
		t.Fatalf("%d contacts, want 3", n)
	}
	// a page drawn under attack but sent once the bucket refilled still
	// needs its solution: 422 with a new page, which carries no challenge
	// now, to send again
	_, stamp, pow = f.page(f.srv, path)
	f.wait(time.Minute)
	code, body := send(t, c, f.srv, path, answer(stamp))
	if pow == 0 || code != 422 || !strings.Contains(body, "very busy") || powRe.MatchString(body) {
		t.Fatalf("unsolved after refill: pow %d, %d %s", pow, code, body)
	}
}

// A tenant's Turnstile key: the page shows the widget and lets its
// script in, a submission without a good token is asked again, Cloudflare
// being down lets the built-in checks decide, and a form whose spam
// settings turn the CAPTCHA off never asks.
func TestTurnstile(t *testing.T) {
	f := setup(t)
	verify := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.Form.Get("secret") != "s3cret" {
			t.Errorf("secret %q", r.Form.Get("secret"))
		}
		switch r.Form.Get("response") {
		case "good":
			_, _ = io.WriteString(w, `{"success": true}`)
		case "down":
			w.WriteHeader(502)
		default:
			_, _ = io.WriteString(w, `{"success": false, "error-codes": ["invalid-input-response"]}`)
		}
	}))
	defer verify.Close()
	f.extra = func(d *public.Deps) {
		d.Settings = func(context.Context, uint64) public.Settings {
			return public.Settings{Turnstile: public.Turnstile{SiteKey: "0xSITE", SecretKey: "s3cret"}}
		}
		d.TurnstileURL = verify.URL
	}
	token, ids := f.form("public")
	path := public.Path + token
	res, err := http.Get(f.srv.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if csp := res.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'unsafe-inline' https://challenges.cloudflare.com") || !strings.Contains(csp, "frame-src https://challenges.cloudflare.com") {
		t.Fatalf("CSP %s", csp)
	}
	if !strings.Contains(string(b), `class="cf-turnstile" data-sitekey="0xSITE"`) || !strings.Contains(string(b), public.TurnstileScript) {
		t.Fatalf("no widget: %s", b)
	}
	c := from(1)
	try := func(response string) (int, string) {
		_, stamp, _ := f.page(f.srv, path)
		f.wait(5 * time.Second)
		v := url.Values{"_stamp": {stamp}, ids["email"]: {fmt.Sprintf("t%d@ledgerly.test", f.n.Add(1))}}
		if response != "" {
			v.Set(public.TurnstileField, response)
		}
		return send(t, c, f.srv, path, v)
	}
	for _, r := range []string{"", "forged"} {
		if code, body := try(r); code != 422 || !strings.Contains(body, "complete the check") {
			t.Fatalf("token %q: %d %s", r, code, body)
		}
	}
	for _, r := range []string{"good", "down"} {
		if code, body := try(r); code != 200 {
			t.Fatalf("token %q: %d %s", r, code, body)
		}
	}
	if n := len(f.all("contact")); n != 2 {
		t.Fatalf("%d contacts, want 2", n)
	}
	// captcha off for this form
	f.ok("record.update", f.formID(token), map[string]any{"entity": forms.EntityForm, "set": map[string]any{"spam": map[string]any{"captcha": false}}})
	f.all(forms.EntityForm)
	body, _, _ := f.page(f.srv, path)
	if strings.Contains(body, `class="cf-turnstile"`) || strings.Contains(body, public.TurnstileScript) {
		t.Fatalf("the widget shows with captcha off")
	}
	if code, body := try(""); code != 200 {
		t.Fatalf("captcha off: %d %s", code, body)
	}
}

// Branding: the tenant's name and logo head the page, the form's theme
// tokens become custom properties (a colour that is not one, a lone
// background, an unknown font are left out), a remote logo's host is let
// into img-src, and an SVG logo is dropped.
func TestBranding(t *testing.T) {
	f := setup(t)
	logo := "https://cdn.ledgerly.test/logo.png"
	f.extra = func(d *public.Deps) {
		d.Settings = func(context.Context, uint64) public.Settings {
			return public.Settings{Name: "Ledgerly", Logo: logo}
		}
	}
	token, _ := f.form("public")
	path := public.Path + token
	theme := map[string]any{"accent": "#ffcc00", "background": "#101010", "text": "red;}body{x:y", "font": "serif", "radius": 12}
	f.ok("record.update", f.formID(token), map[string]any{"entity": forms.EntityForm, "set": map[string]any{"theme": theme}})
	f.all(forms.EntityForm)
	res, err := http.Get(f.srv.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(res.Body)
	res.Body.Close()
	body := string(b)
	if !strings.Contains(body, `<header class="brand"><img src="`+logo+`" alt="Ledgerly logo"><span>Ledgerly</span></header>`) {
		t.Fatalf("no brand: %s", body)
	}
	if csp := res.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "img-src data: https://cdn.ledgerly.test") {
		t.Fatalf("CSP %s", csp)
	}
	m := regexp.MustCompile(`<style>:root:root \{ ([^}]*) \}</style>`).FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("no theme: %s", body)
	}
	for _, want := range []string{"--accent: #ffcc00;", "--on-accent: #000;", "--font: Georgia", "--radius: 12px;"} {
		if !strings.Contains(m[1], want) {
			t.Errorf("theme lacks %q: %s", want, m[1])
		}
	}
	if strings.Contains(m[1], "--bg") || strings.Contains(body, "body{x:y") {
		t.Errorf("theme took a bad value: %s", m[1])
	}
	// a dark accent gets white text; an SVG logo is dropped
	theme = map[string]any{"accent": "#1a237e"}
	raw, _ := json.Marshal(theme)
	f.ok("record.update", f.formID(token), map[string]any{"entity": forms.EntityForm, "set": map[string]any{"theme": json.RawMessage(raw)}})
	f.all(forms.EntityForm)
	logo = "data:image/svg+xml;base64,PHN2Zz48L3N2Zz4="
	body, _, _ = f.page(f.srv, path)
	if !strings.Contains(body, "--on-accent: #fff;") || strings.Contains(body, "<img") || !strings.Contains(body, "<span>Ledgerly</span>") {
		t.Fatalf("dark accent or svg logo: %s", body)
	}
}

// Two processes share the limits through JetStream: one visitor sending
// to both is held to its rate across them, while 1 000 visitors spread
// over both within a minute are all taken, each page drawn by one process
// and sent to the other.
func TestTwoProcesses(t *testing.T) {
	f := setup(t)
	// 20 a second for everyone (a burst of 200), 3 a minute per visitor
	f.extra = func(d *public.Deps) {
		d.Limits = public.Limits{PerForm: 20, PerVisitor: 3, MinFill: time.Millisecond}
	}
	other := f.serve()
	token, ids := f.form("public")
	path := public.Path + token
	srvs := []*httptest.Server{f.srv, other}
	post := func(c *http.Client, i int, wait time.Duration) int {
		_, stamp, _ := f.page(srvs[i%2], path)
		f.wait(wait)
		code, _ := send(t, c, srvs[(i+1)%2], path, url.Values{"_stamp": {stamp}, ids["email"]: {fmt.Sprintf("v%d@ledgerly.test", f.n.Add(1))}})
		return code
	}
	one := from(2)
	codes := []int{}
	for i := 0; i < 6; i++ {
		codes = append(codes, post(one, i, 10*time.Millisecond))
	}
	if fmt.Sprint(codes) != "[200 200 200 429 429 429]" {
		t.Fatalf("one visitor over two processes: %v", codes)
	}
	const visitors = 1000
	refused := 0
	for n := 0; n < visitors; n++ {
		// 127.0.<1+n/250>.<1+n%250>: another visitor each
		ip := net.IPv4(127, 0, byte(1+n/250), byte(1+n%250))
		d := &net.Dialer{LocalAddr: &net.TCPAddr{IP: ip}}
		c := &http.Client{Transport: &http.Transport{DialContext: d.DialContext}}
		if code := post(c, n, 55*time.Millisecond); code != 200 {
			refused++
		}
		c.CloseIdleConnections()
	}
	if refused > 0 {
		t.Fatalf("%d of %d spread visitors refused", refused, visitors)
	}
	if got := len(f.all("contact")); got != visitors+3 {
		t.Fatalf("%d contacts, want %d", got, visitors+3)
	}
}

// With FORMS_PAGES_DIR set, writes the public page in its states (plain,
// with the error summary, branded and themed under a challenge, with
// steps) for an accessibility check in a browser (axe); skipped otherwise.
func TestWritePages(t *testing.T) {
	dir := os.Getenv("FORMS_PAGES_DIR")
	if dir == "" {
		t.Skip("FORMS_PAGES_DIR not set")
	}
	f := setup(t)
	f.extra = func(d *public.Deps) {
		d.Limits = public.Limits{PerForm: 0.1, PerVisitor: 100, MinFill: time.Millisecond}
		d.Settings = func(context.Context, uint64) public.Settings {
			return public.Settings{Name: "Ledgerly", Logo: "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="}
		}
	}
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name+".html"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	token, ids := f.form("public")
	path := public.Path + token
	body, stamp, _ := f.page(f.srv, path)
	write("plain", body)
	f.wait(10 * time.Millisecond)
	_, body = send(t, from(1), f.srv, path, url.Values{"_stamp": {stamp}, ids["name"]: {"Sam"}})
	write("errors", body)
	f.ok("record.update", f.formID(token), map[string]any{"entity": forms.EntityForm, "set": map[string]any{"theme": map[string]any{"accent": "#0b7a4b", "font": "serif", "radius": 10}}})
	f.all(forms.EntityForm)
	_, stamp, _ = f.page(f.srv, path) // empties the bucket for the next page
	f.wait(10 * time.Millisecond)
	send(t, from(1), f.srv, path, url.Values{"_stamp": {stamp}, ids["email"]: {"a@b.test"}})
	body, _, pow := f.page(f.srv, path)
	if pow == 0 {
		t.Fatal("no challenge")
	}
	write("branded", body)
	steps, _ := f.stepsForm()
	body, _, _ = f.page(f.srv, public.Path+steps)
	write("steps", body)
}
