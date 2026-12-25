package public_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/forms"
	"github.com/SgtFlame/foundation/backend/features/forms/public"
	"github.com/SgtFlame/foundation/backend/features/live/bus"
	"github.com/SgtFlame/foundation/backend/features/live/natsd"
	"github.com/SgtFlame/foundation/backend/features/live/project"
	"github.com/SgtFlame/foundation/backend/features/records/data"
	"github.com/SgtFlame/foundation/backend/features/records/entities"
	"github.com/SgtFlame/foundation/backend/features/records/files"
	"github.com/gin-gonic/gin"
	"github.com/nats-io/nats.go/jetstream"
)

type fixture struct {
	t    *testing.T
	p    *project.Projections
	bus  *bus.Bus
	deps *data.Deps
	srv  *httptest.Server
	n    atomic.Int64
	mu   sync.Mutex
	now  time.Time
	js   jetstream.JetStream
	// extra changes the deps every server of the fixture uses
	extra func(*public.Deps)
}

func args() features.ServiceArgs {
	return features.ServiceArgs{Ctx: context.Background(), Principal: features.LocalPrincipal()}
}

func setup(t *testing.T) *fixture {
	gin.SetMode(gin.TestMode)
	reg := extensions.NewRegistry()
	var entityDeps entities.Deps
	var deps data.Deps
	entities.Contribute(reg, func() entities.Deps { return entityDeps })
	data.Contribute(reg, func() data.Deps { return deps })
	forms.Contribute(reg, func() data.Deps { return deps })
	ns := natsd.StartTest(t)
	p := project.New(ns.JS(), reg)
	t.Cleanup(p.Close)
	f := &fixture{t: t, p: p, bus: bus.New(p), now: time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)}
	deps = data.Deps{Projections: p, Bus: f.bus, Files: files.New(ns.JS())}
	f.deps = &deps
	entityDeps = entities.Deps{Projections: p, OnPublish: func(a features.ServiceArgs) error { return data.Follow(a, deps) }}
	for _, name := range []string{forms.EntityForm, forms.EntityField, forms.EntityTarget, forms.EntitySubmission} {
		raw, _ := os.ReadFile(filepath.Join("../app/files/entities", name+".json"))
		var e map[string]any
		_ = json.Unmarshal(raw, &e)
		delete(e, "owner")
		f.ok("entity.import", e["id"].(string), map[string]any{"entity": e})
		f.publish(e["id"].(string))
	}
	f.ok("entity.create", "contact", map[string]any{"name": "Contact", "titleField": "name", "fields": []any{
		map[string]any{"name": "email", "type": "text", "required": true},
		map[string]any{"name": "name", "type": "text"},
		map[string]any{"name": "source", "type": "text"},
		map[string]any{"name": "size", "type": "number"},
		map[string]any{"name": "news", "type": "bool"},
		map[string]any{"name": "cv", "type": "file"},
	}})
	f.publish("contact")
	f.js = ns.JS()
	f.srv = f.serve()
	return f
}

// serve starts a server of the public pages over the fixture's JetStream:
// a second call is a second process.
func (f *fixture) serve() *httptest.Server {
	router := gin.New()
	public.Register(router, func() public.Deps {
		d := public.Deps{Records: *f.deps, JetStream: func(context.Context, uint64) (jetstream.JetStream, error) { return f.js, nil },
			Now: func() time.Time { f.mu.Lock(); defer f.mu.Unlock(); return f.now }}
		if f.extra != nil {
			f.extra(&d)
		}
		return d
	})
	srv := httptest.NewServer(router)
	f.t.Cleanup(srv.Close)
	return srv
}

func (f *fixture) wait(d time.Duration) { f.mu.Lock(); f.now = f.now.Add(d); f.mu.Unlock() }

func (f *fixture) exec(typ, target string, a any) bus.Result {
	raw, _ := json.Marshal(a)
	return f.bus.Execute(bus.Request{ServiceArgs: args(), ID: fmt.Sprintf("c%d", f.n.Add(1)), Type: typ, Target: target, Args: raw})
}

func (f *fixture) ok(typ, target string, a any) bus.Result {
	f.t.Helper()
	res := f.exec(typ, target, a)
	if res.Common.Code >= 300 {
		f.t.Fatalf("%s: %s %+v", typ, res.Common.Message, res.Problems)
	}
	return res
}

func (f *fixture) publish(id string) {
	f.t.Helper()
	res := f.ok("entity.publish", id, map[string]any{"rev": 1})
	if _, err := f.p.WaitFor(context.Background(), features.LocalTenantID, entities.PublishedProjector, "entity."+id, res.Seq, 3*time.Second); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) all(entity string) []data.Record {
	f.t.Helper()
	if err := f.p.Settle(context.Background(), features.LocalTenantID, data.Projector); err != nil {
		f.t.Fatal(err)
	}
	res, err := data.Find(args(), *f.deps, data.Query{Entity: entity})
	if err != nil {
		f.t.Fatal(err)
	}
	return res.Records
}

func str(r data.Record, field string) string {
	var s string
	_ = json.Unmarshal(r[field], &s)
	return s
}

// form makes and publishes a form for audience and returns its token and
// its fields' ids by name.
func (f *fixture) form(audience string) (string, map[string]string) {
	form := f.ok("record.create", "", map[string]any{"entity": forms.EntityForm, "values": map[string]any{
		"title": "Join the waitlist", "entity": "contact", "match": "email", "audience": audience,
		"description": "Hear when Axiom opens.", "confirmation": map[string]any{"message": "You're on the list."},
	}}).Target
	ids := map[string]string{}
	field := func(name string, v map[string]any) {
		v["form"] = form
		ids[name] = f.ok("record.create", "", map[string]any{"entity": forms.EntityField, "values": v}).Target
	}
	field("email", map[string]any{"kind": "text", "label": "Work email", "required": true, "target": map[string]any{"record": "primary", "field": "email"}})
	field("name", map[string]any{"kind": "text", "label": "Your name", "target": map[string]any{"record": "primary", "field": "name"}})
	field("size", map[string]any{"kind": "number", "label": "Team size", "target": map[string]any{"record": "primary", "field": "size"}})
	field("news", map[string]any{"kind": "bool", "label": "Send me news", "target": map[string]any{"record": "primary", "field": "news"}})
	field("source", map[string]any{"kind": "hidden", "fromQuery": "utm_campaign", "target": map[string]any{"record": "primary", "field": "source"}})
	f.all(forms.EntityField)
	f.ok(forms.PublishID, form, map[string]any{})
	for _, r := range f.all(forms.EntityForm) {
		if str(r, "_id") == form {
			return str(r, "token"), ids
		}
	}
	f.t.Fatal("no form")
	return "", nil
}

var stampRe = regexp.MustCompile(`name="_stamp" value="([^"]+)"`)

func (f *fixture) get(path string) (int, string) {
	f.t.Helper()
	res, err := http.Get(f.srv.URL + path)
	if err != nil {
		f.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

func (f *fixture) stamp(path string) string {
	f.t.Helper()
	code, body := f.get(path)
	m := stampRe.FindStringSubmatch(body)
	if code != 200 || m == nil {
		f.t.Fatalf("GET %s: %d %s", path, code, body)
	}
	return strings.ReplaceAll(m[1], "&#43;", "+")
}

func (f *fixture) post(path string, v url.Values) (int, string) {
	f.t.Helper()
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := c.PostForm(f.srv.URL+path, v)
	if err != nil {
		f.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

// A visitor fills in a public form: the page renders with its fields, the
// answers become a contact as the publisher (the hidden field from the
// link), a second submission of one page is dropped, and a missing answer
// shows the error summary with what was typed kept.
func TestSubmit(t *testing.T) {
	f := setup(t)
	token, ids := f.form("public")
	path := public.Path + token + "?utm_campaign=launch"
	code, body := f.get(path)
	if code != 200 || !strings.Contains(body, "Join the waitlist") || !strings.Contains(body, `for="f-`+ids["email"]+`"`) || strings.Contains(body, ids["source"]) {
		t.Fatalf("page %d %s", code, body)
	}
	stamp := f.stamp(path)
	f.wait(10 * time.Second)
	code, body = f.post(path, url.Values{"_stamp": {stamp}, ids["email"]: {"dana@ledgerly.test"}, ids["name"]: {"Dana"}, ids["size"]: {"12"}, ids["news"]: {"true"}})
	if code != 200 || !strings.Contains(body, "on the list") {
		t.Fatalf("submit %d %s", code, body)
	}
	contacts := f.all("contact")
	if len(contacts) != 1 || str(contacts[0], "source") != "launch" || string(contacts[0]["size"]) != "12" || string(contacts[0]["news"]) != "true" {
		t.Fatalf("contacts %v", contacts)
	}
	subs := f.all(forms.EntitySubmission)
	if len(subs) != 1 || len(subs[0]["submitter"]) != 0 && string(subs[0]["submitter"]) != "null" {
		t.Fatalf("submissions %v", subs)
	}
	// The same page again is thanked and dropped
	code, _ = f.post(path, url.Values{"_stamp": {stamp}, ids["email"]: {"sam@ledgerly.test"}})
	if code != 200 || len(f.all("contact")) != 1 {
		t.Fatalf("a replay was taken: %d", code)
	}
	// A missing answer: 422, the summary, the name kept
	stamp = f.stamp(path)
	f.wait(10 * time.Second)
	code, body = f.post(path, url.Values{"_stamp": {stamp}, ids["name"]: {"Sam"}})
	if code != 422 || !strings.Contains(body, `role="alert"`) || !strings.Contains(body, `href="#f-`+ids["email"]+`"`) || !strings.Contains(body, `value="Sam"`) {
		t.Fatalf("refusal %d %s", code, body)
	}
}

// Bots: a filled honeypot, a page sent too fast or with a forged stamp is
// thanked and dropped; one visitor past the limit gets 429.
func TestSpam(t *testing.T) {
	f := setup(t)
	token, ids := f.form("public")
	path := public.Path + token
	send := func(extra url.Values, wait time.Duration) int {
		v := url.Values{"_stamp": {f.stamp(path)}, ids["email"]: {fmt.Sprintf("bot%d@spam.test", f.n.Add(1))}}
		for k, x := range extra {
			v[k] = x
		}
		f.wait(wait)
		code, _ := f.post(path, v)
		return code
	}
	if c := send(url.Values{public.Honeypot: {"http://spam.test"}}, 10*time.Second); c != 200 {
		t.Fatalf("honeypot %d", c)
	}
	if c := send(nil, time.Second); c != 200 {
		t.Fatalf("too fast %d", c)
	}
	if c := send(url.Values{"_stamp": {"1.2.3"}}, 10*time.Second); c != 200 {
		t.Fatalf("forged %d", c)
	}
	if n := len(f.all("contact")); n != 0 {
		t.Fatalf("bots made %d contacts", n)
	}
	// Five a minute from one visitor, then 429 until it refills
	codes := []int{}
	for i := 0; i < 8; i++ {
		codes = append(codes, send(nil, 3*time.Second))
	}
	if codes[0] != 200 || codes[len(codes)-1] != 429 {
		t.Fatalf("rate limit codes %v", codes)
	}
	f.wait(time.Minute)
	if c := send(nil, 3*time.Second); c != 200 {
		t.Fatalf("after a minute: %d", c)
	}
}

// Only published public forms have a page; an internal form's link, an
// unknown token and an unpublished form are not found.
func TestNotFound(t *testing.T) {
	f := setup(t)
	internal, _ := f.form("internal")
	pub, _ := f.form("public")
	for _, tok := range []string{internal, "f1_00000000000000000000000000000000", "nonsense", "f9_" + strings.Repeat("a", 32)} {
		if code, _ := f.get(public.Path + tok); code != 404 {
			t.Errorf("%s: %d", tok, code)
		}
	}
	var id string
	for _, r := range f.all(forms.EntityForm) {
		if str(r, "token") == pub {
			id = str(r, "_id")
		}
	}
	f.ok(forms.UnpublishID, id, map[string]any{})
	f.all(forms.EntityForm)
	if code, _ := f.get(public.Path + pub); code != 404 {
		t.Errorf("unpublished: %d", code)
	}
}

// The submitter principal may send form.submit for its own form and
// nothing else: not another form, not an internal one.
func TestSubmitterPrincipal(t *testing.T) {
	f := setup(t)
	internal, ids := f.form("internal")
	_ = internal
	var formID string
	for _, r := range f.all(forms.EntityForm) {
		formID = str(r, "_id")
	}
	sub := features.ServiceArgs{Ctx: context.Background(), Principal: features.SubmitterPrincipal(features.LocalTenantID, formID)}
	send := func(as features.ServiceArgs, typ string, a any) bus.Result {
		raw, _ := json.Marshal(a)
		return f.bus.Execute(bus.Request{ServiceArgs: as, ID: fmt.Sprintf("s%d", f.n.Add(1)), Type: typ, Args: raw})
	}
	if r := send(sub, forms.SubmitID, map[string]any{"form": formID, "answers": map[string]any{ids["email"]: "x@y.test"}}); r.Common.Code < 400 {
		t.Errorf("an internal form took a visitor's submission")
	}
	if r := send(sub, forms.SubmitID, map[string]any{"form": "123", "answers": map[string]any{}}); r.Common.Code < 400 || !strings.Contains(fmt.Sprint(r.Problems), "another form") {
		t.Errorf("another form: %d %+v", r.Common.Code, r.Problems)
	}
	if r := send(sub, "record.create", map[string]any{"entity": "contact", "values": map[string]any{"email": "x@y.test"}}); r.Common.Code != 403 {
		t.Errorf("record.create as a visitor: %d", r.Common.Code)
	}
}

// A confirmation with a redirect says where it goes and in how many
// seconds, with a link, and goes there without scripts too; an address a
// form may not send people to leaves the message alone.
// The button that sends a form says what its settings say, as text, at
// once (forge 45h).
func TestSubmitText(t *testing.T) {
	f := setup(t)
	token, _ := f.form("public")
	for _, c := range []struct{ text, want string }{{"", "Send"}, {"Join", "Join"}, {"<b>Join</b>", "&lt;b&gt;Join&lt;/b&gt;"}} {
		f.ok("record.update", f.formID(token), map[string]any{"entity": forms.EntityForm, "set": map[string]any{"submitText": c.text}})
		f.all(forms.EntityForm)
		if _, body := f.get(public.Path + token); !strings.Contains(body, `<button type="submit">`+c.want+`</button>`) {
			t.Errorf("%q: no button saying %s", c.text, c.want)
		}
	}
}

func TestRedirect(t *testing.T) {
	f := setup(t)
	token, ids := f.form("public")
	path := public.Path + token
	n := 0
	done := func(conf map[string]any) string {
		t.Helper()
		f.ok("record.update", f.formID(token), map[string]any{"entity": forms.EntityForm, "set": map[string]any{"confirmation": conf}})
		f.all(forms.EntityForm)
		stamp := f.stamp(path)
		f.wait(time.Minute)
		n++
		code, body := f.post(path, url.Values{"_stamp": {stamp}, ids["email"]: {fmt.Sprintf("dana%d@ledgerly.test", n)}})
		if code != 200 || !strings.Contains(body, "on the list") {
			t.Fatalf("submit %d %s", code, body)
		}
		return body
	}
	body := done(map[string]any{"message": "You're on the list.", "redirect": "https://www.trafnoai.com/?a=1&b=2", "seconds": 8})
	for _, want := range []string{`Redirecting to trafnoai.com in <span id="count">8 seconds</span>. Click <a id="go" href="https://www.trafnoai.com/?a=1&amp;b=2" target="_top">here</a> to go there now.`,
		`<noscript><meta http-equiv="refresh" content="8;url=https://www.trafnoai.com/?a=1&amp;b=2"></noscript>`, `data-seconds="8"`} {
		if !strings.Contains(body, want) {
			t.Errorf("no %s in %s", want, body[:strings.Index(body, "<script>")])
		}
	}
	if body := done(map[string]any{"message": "You're on the list.", "redirect": "/p/1/thanks", "site": "<b>Us</b>", "seconds": 1}); !strings.Contains(body, `Redirecting to &lt;b&gt;Us&lt;/b&gt; in <span id="count">1 second</span>`) {
		t.Errorf("a named path: %s", body)
	}
	if body := done(map[string]any{"message": "You're on the list.", "redirect": "javascript:alert(1)"}); strings.Contains(body, "Redirecting to") || strings.Contains(body, "alert(1)") {
		t.Errorf("a script address: %s", body)
	}
	if n := len(f.all("contact")); n != 3 {
		t.Errorf("%d contacts", n)
	}
	// Publishing refuses such an address, saying where
	if res := f.exec(forms.PublishID, f.formID(token), map[string]any{}); res.Common.Code < 400 || len(res.Problems) != 1 || res.Problems[0].Path != "confirmation.redirect" {
		t.Errorf("publish: %+v", res)
	}
}
