package public_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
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
	"github.com/SgtFlame/foundation/backend/features/approvals/public"
	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/live"
	"github.com/SgtFlame/foundation/backend/features/live/bus"
	"github.com/SgtFlame/foundation/backend/features/live/natsd"
	"github.com/SgtFlame/foundation/backend/features/live/project"
	"github.com/SgtFlame/foundation/backend/features/records/data"
	"github.com/SgtFlame/foundation/backend/features/records/entities"
	"github.com/gin-gonic/gin"
	"github.com/nats-io/nats.go/jetstream"
	"gorm.io/gorm"
)

const guestID = 77

// decided is what the stand-in for approvals.request.decide received.
type decided struct {
	Target, Verdict, Comment string
	Version                  int64
	User                     uint64
	Guest                    bool
}

type fixture struct {
	t     *testing.T
	p     *project.Projections
	bus   *bus.Bus
	deps  *data.Deps
	js    jetstream.JetStream
	n     atomic.Int64
	mu    sync.Mutex
	now   time.Time
	codes []string
	got   []decided
	// signedIn is the connections holding a sign-in, by id → account;
	// started the hand-off sign-ins started (connection, return, nonce).
	signedIn map[string]string
	started  [][3]string
	// lag is how long after a decision is committed its record can be read
	lag    time.Duration
	writes sync.WaitGroup
	// root is the knowledge base's
	root string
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
	f := &fixture{t: t, root: t.TempDir(), now: time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)}
	// A stand-in for the approvals app's command: it notes what it gets and
	// makes the decision's record, after f.lag
	live.Projectors.Register(reg, live.Projector{Descriptor: extensions.Descriptor{ID: "test.review"}, Title: "Decisions", Area: live.AppArea("test"),
		Fold: func(fd live.Fold) (json.RawMessage, error) { return json.RawMessage(`{}`), nil }})
	live.Commands.Register(reg, live.Command{
		Descriptor: extensions.Descriptor{ID: "approvals.request.decide"}, Title: "Decide", Area: live.AppArea("test"), TargetType: "review", Guests: true,
		Projection: "test.review", Action: "record.read", Events: []string{"decided"},
		Decide: func(d live.Decision) ([]live.NewEvent, []live.Problem) {
			var a struct {
				Verdict, Comment string
				Version          int64
			}
			_ = json.Unmarshal(d.Args, &a)
			if a.Version == 99 {
				return nil, []live.Problem{{Code: "version_changed", Message: "another version"}}
			}
			f.mu.Lock()
			f.got = append(f.got, decided{Target: d.Target.ID, Verdict: a.Verdict, Comment: a.Comment, Version: a.Version, User: d.Principal.UserID, Guest: d.Principal.Guest})
			lag, id := f.lag, fmt.Sprintf("dc%d", len(f.got))
			f.mu.Unlock()
			raw, _ := json.Marshal(map[string]any{"entity": "apprDecision", "values": map[string]any{"request": d.Target.ID, "by": fmt.Sprint(d.Principal.UserID),
				"verdict": a.Verdict, "comment": a.Comment, "version": a.Version}})
			f.writes.Add(1)
			time.AfterFunc(lag, func() {
				defer f.writes.Done()
				if res := f.bus.Execute(bus.Request{ServiceArgs: args(), ID: "made-" + id, Type: "record.create", Target: id, Args: raw}); res.Common.Code >= 300 {
					t.Errorf("the decision's record: %s %+v", res.Common.Message, res.Problems)
				}
			})
			return []live.NewEvent{{Type: "decided", Data: map[string]string{"verdict": a.Verdict}}}, nil
		},
	})
	ns := natsd.StartTest(t)
	f.p = project.New(ns.JS(), reg)
	t.Cleanup(f.p.Close)
	t.Cleanup(f.writes.Wait)
	f.bus = bus.New(f.p)
	deps = data.Deps{Projections: f.p, Bus: f.bus, Users: func(tenant uint64, ids []uint64) map[uint64]data.User {
		return map[uint64]data.User{guestID: {Username: "priya@beanthere.example", DisplayName: "Priya"}}
	}}
	f.deps = &deps
	entityDeps = entities.Deps{Projections: f.p, OnPublish: func(a features.ServiceArgs) error { return data.Follow(a, deps) }}
	for _, name := range []string{"apprLink", "apprRequest", "apprDecision", "apprConnect", "apprShare"} {
		raw, err := os.ReadFile(filepath.Join("../app/files/entities", name+".json"))
		if err != nil {
			t.Fatal(err)
		}
		var e map[string]any
		_ = json.Unmarshal(raw, &e)
		delete(e, "owner")
		delete(e, "access")
		f.ok("entity.import", name, map[string]any{"entity": e})
		res := f.ok("entity.publish", name, map[string]any{"rev": 1})
		if _, err := f.p.WaitFor(context.Background(), features.LocalTenantID, entities.PublishedProjector, "entity."+name, res.Seq, 3*time.Second); err != nil {
			t.Fatal(err)
		}
	}
	authz.SetGuests(func(_ context.Context, _ *gorm.DB, tenant, user uint64) (bool, error) { return user == guestID, nil })
	t.Cleanup(func() { authz.SetGuests(nil) })
	f.js = ns.JS()
	return f
}

// serve starts a server of the review pages: a second call is a second
// process over the same JetStream.
func (f *fixture) serve() *httptest.Server {
	router := gin.New()
	public.Register(router, func() public.Deps {
		return public.Deps{Records: *f.deps, Root: func() string { return f.root }, JetStream: func(context.Context, uint64) (jetstream.JetStream, error) { return f.js, nil },
			Now: func() time.Time { f.mu.Lock(); defer f.mu.Unlock(); return f.now },
			Send: func(_ context.Context, l public.Link, to, code string) error {
				if to != "priya@beanthere.example" || l.By != 1 || l.Connection != "4242" {
					return fmt.Errorf("sent %s to %s through %s for %d", code, to, l.Connection, l.By)
				}
				f.mu.Lock()
				f.codes = append(f.codes, code)
				f.mu.Unlock()
				return nil
			},
			SignIn: func(_ context.Context, tenant uint64, connection, returnTo, nonce string) (string, error) {
				f.mu.Lock()
				defer f.mu.Unlock()
				f.started = append(f.started, [3]string{connection, returnTo, nonce})
				return "https://provider.example/authorize?state=h1_x", nil
			},
			SignedIn: func(_ context.Context, tenant uint64, connection string) (string, bool) {
				f.mu.Lock()
				defer f.mu.Unlock()
				a, ok := f.signedIn[connection]
				return a, ok
			}}
	})
	srv := httptest.NewServer(router)
	f.t.Cleanup(srv.Close)
	return srv
}

func (f *fixture) wait(d time.Duration) { f.mu.Lock(); f.now = f.now.Add(d); f.mu.Unlock() }

func (f *fixture) ok(typ, target string, a any) bus.Result {
	f.t.Helper()
	raw, _ := json.Marshal(a)
	res := f.bus.Execute(bus.Request{ServiceArgs: args(), ID: fmt.Sprintf("c%d", f.n.Add(1)), Type: typ, Target: target, Args: raw})
	if res.Common.Code >= 300 {
		f.t.Fatalf("%s: %s %+v", typ, res.Common.Message, res.Problems)
	}
	return res
}

func (f *fixture) lastCode() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.codes) == 0 {
		return ""
	}
	return f.codes[len(f.codes)-1]
}

// link makes a review link record and gives its token.
func (f *fixture) link(id string, values map[string]any) string {
	token := "r1_" + strings.Repeat("A", 39) + id[len(id)-4:]
	v := map[string]any{"title": "Bean There", "token": token, "guest": fmt.Sprint(guestID), "by": "1", "connection": "4242",
		"expiresAt": "2027-01-08T12:00:00Z", "revoked": false}
	for k, x := range values {
		v[k] = x
	}
	f.ok("record.create", id, map[string]any{"entity": "apprLink", "values": v})
	return token
}

func browser() *http.Client {
	jar, _ := cookiejar.New(nil)
	return &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return nil }}
}

func get(t *testing.T, c *http.Client, u string) (int, string) {
	t.Helper()
	res, err := c.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

func post(t *testing.T, c *http.Client, u string, v url.Values) (int, string) {
	t.Helper()
	res, err := c.PostForm(u, v)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

var versionRe = regexp.MustCompile(`name="version" value="(\d+)"`)

// A link opens nothing without the emailed code; the code opens a session
// in that browser alone; the guest sees the waiting requests naming them
// and decides as themselves, a guest.
func TestReviewLink(t *testing.T) {
	f := setup(t)
	srv := f.serve()
	token := f.link("lnk1", nil)
	f.ok("record.create", "rq1", map[string]any{"entity": "apprRequest", "values": map[string]any{"entity": "gtmContentItem", "record": "launch", "title": "Launch post",
		"shown": "Launch post\n\nBeans for everyone.", "version": 4, "requestedBy": "1", "approvers": []string{fmt.Sprint(guestID)}, "status": "waiting"}})
	f.ok("record.create", "rq2", map[string]any{"entity": "apprRequest", "values": map[string]any{"entity": "gtmContentItem", "record": "other", "title": "Someone else's",
		"shown": "Not for Priya", "version": 2, "requestedBy": "1", "approvers": []string{"8"}, "status": "waiting"}})
	f.ok("record.create", "rq3", map[string]any{"entity": "apprRequest", "values": map[string]any{"entity": "gtmContentItem", "record": "teaser", "title": "Teaser",
		"shown": "Soon.", "version": 7, "requestedBy": "1", "approvers": []string{fmt.Sprint(guestID)}, "status": "waiting"}})
	time.Sleep(300 * time.Millisecond)

	priya := browser()
	code, body := get(t, priya, srv.URL+"/r/"+token)
	if code != 200 || !strings.Contains(body, "Email me a code") || !strings.Contains(body, "p••••@beanthere.example") || strings.Contains(body, "Launch post") {
		t.Fatalf("the page before the code (%d): %s", code, body)
	}
	if code, _ := post(t, priya, srv.URL+"/r/"+token, url.Values{"request": {"rq1"}, "verdict": {"approve"}, "version": {"4"}}); code != http.StatusUnauthorized || len(f.got) != 0 {
		t.Errorf("a decision without the code: %d, %v", code, f.got)
	}
	if code, body := post(t, priya, srv.URL+"/r/"+token+"/code", nil); code != 200 || !strings.Contains(body, "We sent a six-digit code") {
		t.Fatalf("sending a code (%d): %s", code, body)
	}
	sent := f.lastCode()
	if len(sent) != 6 {
		t.Fatalf("the code sent is %q", sent)
	}

	// A forwarded link: another browser with a wrong code gets nothing
	other := browser()
	if code, _ := post(t, other, srv.URL+"/r/"+token+"/verify", url.Values{"code": {"000000"}}); code != http.StatusBadRequest {
		t.Errorf("a wrong code: %d", code)
	}
	if _, body := get(t, other, srv.URL+"/r/"+token); strings.Contains(body, "Launch post") {
		t.Errorf("a wrong code opened the page")
	}

	// The right code, through a second process
	srv2 := f.serve()
	code, body = post(t, priya, srv2.URL+"/r/"+token+"/verify", url.Values{"code": {sent}})
	if code != 200 || !strings.Contains(body, "Launch post") || !strings.Contains(body, "Beans for everyone.") || !strings.Contains(body, "Teaser") || strings.Contains(body, "Not for Priya") {
		t.Fatalf("the page after the code (%d): %s", code, body)
	}
	if code, _ := post(t, browser(), srv.URL+"/r/"+token+"/verify", url.Values{"code": {sent}}); code == 200 {
		t.Errorf("a code worked twice")
	}

	// Ask for changes needs a comment; then approve one, as the guest
	if code, body := post(t, priya, srv.URL+"/r/"+token, url.Values{"request": {"rq1"}, "verdict": {"changes"}, "version": {"4"}}); code != http.StatusBadRequest || !strings.Contains(body, "Say what should change") {
		t.Errorf("changes without a comment (%d)", code)
	}
	code, body = post(t, priya, srv.URL+"/r/"+token, url.Values{"request": {"rq1"}, "verdict": {"approve"}, "version": {"4"}, "comment": {"Love it"}})
	if code != 200 || !strings.Contains(body, "Approved. Thank you.") {
		t.Fatalf("approving (%d): %s", code, body)
	}
	if len(f.got) != 1 || f.got[0] != (decided{Target: "rq1", Verdict: "approve", Comment: "Love it", Version: 4, User: guestID, Guest: true}) {
		t.Errorf("decided %+v", f.got)
	}
	if code, body := post(t, priya, srv.URL+"/r/"+token, url.Values{"request": {"rq3"}, "verdict": {"approve"}, "version": {"99"}}); code != http.StatusConflict || !strings.Contains(body, "changed since you opened") {
		t.Errorf("a stale version (%d)", code)
	}

	// The session is the link's: another link for the same guest asks again
	token2 := f.link("lnk2", map[string]any{"title": "Other client"})
	time.Sleep(200 * time.Millisecond)
	if _, body := get(t, priya, srv.URL+"/r/"+token2); !strings.Contains(body, "Email me a code") {
		t.Errorf("one link's session opened another: %s", body)
	}

	// Revoked, it opens nothing
	f.ok("record.update", "lnk1", map[string]any{"entity": "apprLink", "set": map[string]any{"revoked": true}})
	time.Sleep(200 * time.Millisecond)
	if code, body := get(t, priya, srv.URL+"/r/"+token); code != 404 || !strings.Contains(body, "This link does not work") {
		t.Errorf("a revoked link (%d)", code)
	}
}

// Approve all, and a single decision, show the page only once the decisions
// can be read, so what the guest just decided is not listed as waiting
// again (forge 099-019).
func TestDecisionsReadBack(t *testing.T) {
	f := setup(t)
	f.lag = 400 * time.Millisecond
	srv := f.serve()
	token := f.link("lnk1", nil)
	for i := 1; i <= 4; i++ {
		f.ok("record.create", fmt.Sprintf("rq%d", i), map[string]any{"entity": "apprRequest", "values": map[string]any{"entity": "gtmContentItem", "record": fmt.Sprintf("post%d", i),
			"title": fmt.Sprintf("Post %d", i), "shown": "Beans.", "version": i, "requestedBy": "1", "approvers": []string{fmt.Sprint(guestID)}, "status": "waiting"}})
	}
	time.Sleep(300 * time.Millisecond)
	priya := browser()
	post(t, priya, srv.URL+"/r/"+token+"/code", nil)
	if _, body := post(t, priya, srv.URL+"/r/"+token+"/verify", url.Values{"code": {f.lastCode()}}); !strings.Contains(body, "Waiting for you (4)") {
		t.Fatalf("the page before deciding: %s", body)
	}
	if code, body := post(t, priya, srv.URL+"/r/"+token, url.Values{"request": {"rq1"}, "verdict": {"changes"}, "version": {"1"}, "comment": {"Shorter"}}); code != 200 || !strings.Contains(body, "Waiting for you (3)") || !strings.Contains(body, "You asked for changes") {
		t.Errorf("the page after one decision (%d): %s", code, body)
	}
	if code, body := post(t, priya, srv.URL+"/r/"+token, url.Values{"all": {"1"}}); code != 200 || !strings.Contains(body, "Everything waiting was approved") || !strings.Contains(body, "Nothing waits for your decision.") {
		t.Errorf("the page after Approve all (%d): %s", code, body)
	}
	if len(f.got) != 4 {
		t.Errorf("decided %+v", f.got)
	}
}

// Five wrong codes lock the link for an hour; codes expire; a link sends
// at most three codes in ten minutes; an expired link opens nothing.
func TestReviewCodes(t *testing.T) {
	f := setup(t)
	srv := f.serve()
	token := f.link("lnk1", nil)
	time.Sleep(200 * time.Millisecond)
	b := browser()
	for i := 0; i < 3; i++ {
		if code, _ := post(t, b, srv.URL+"/r/"+token+"/code", nil); code != 200 {
			t.Fatalf("code %d: %d", i, code)
		}
	}
	if code, body := post(t, b, srv.URL+"/r/"+token+"/code", nil); code != http.StatusTooManyRequests || !strings.Contains(body, "wait ten minutes") {
		t.Errorf("a fourth code: %d", code)
	}
	sent := f.lastCode()
	f.wait(11 * time.Minute)
	if code, body := post(t, b, srv.URL+"/r/"+token+"/verify", url.Values{"code": {sent}}); code != http.StatusBadRequest || !strings.Contains(body, "expired") {
		t.Errorf("an expired code: %d", code)
	}
	post(t, b, srv.URL+"/r/"+token+"/code", nil)
	sent = f.lastCode()
	for i := 0; i < 5; i++ {
		post(t, b, srv.URL+"/r/"+token+"/verify", url.Values{"code": {"999999"}})
	}
	if code, body := post(t, b, srv.URL+"/r/"+token+"/verify", url.Values{"code": {sent}}); code != http.StatusTooManyRequests || !strings.Contains(body, "locked") {
		t.Errorf("the right code after five wrong ones: %d", code)
	}
	f.wait(61 * time.Minute)
	post(t, b, srv.URL+"/r/"+token+"/code", nil)
	if code, _ := post(t, b, srv.URL+"/r/"+token+"/verify", url.Values{"code": {f.lastCode()}}); code != 200 {
		t.Errorf("a new code after the lock: %d", code)
	}

	// Not a token, or a link past its date
	if code, _ := get(t, b, srv.URL+"/r/nonsense"); code != 404 {
		t.Errorf("a bad token: %d", code)
	}
	f.wait(31 * 24 * time.Hour)
	if code, _ := get(t, b, srv.URL+"/r/"+token); code != 404 {
		t.Errorf("an expired link: %d", code)
	}
}

func TestTenantOfToken(t *testing.T) {
	good := "r12_" + strings.Repeat("a", 43)
	if n, ok := public.TenantOfToken(good); !ok || n != 12 {
		t.Errorf("%s: %d %v", good, n, ok)
	}
	for _, bad := range []string{"", "f12_" + strings.Repeat("a", 43), "r0_" + strings.Repeat("a", 43), "r12_" + strings.Repeat("a", 42), "r12_" + strings.Repeat("!", 43), "rx_" + strings.Repeat("a", 43)} {
		if _, ok := public.TenantOfToken(bad); ok {
			t.Errorf("%q is a token", bad)
		}
	}
	_ = versionRe
}

// A client connects an account from their review page (forge 66d-4a):
// only after the code, only the requests asked of them, by a link that
// starts the network's sign-in with a nonce cookie for the callback; once
// the connection holds the sign-in the page says so and marks the request
// connected.
func TestConnectAccount(t *testing.T) {
	f := setup(t)
	srv := f.serve()
	token := f.link("lnk1", nil)
	f.ok("record.create", "cn1", map[string]any{"entity": "apprConnect", "values": map[string]any{"title": "Bean There's Facebook Page", "guest": fmt.Sprint(guestID), "by": "1",
		"connection": "5151", "network": "facebook", "status": "asked"}})
	f.ok("record.create", "cn2", map[string]any{"entity": "apprConnect", "values": map[string]any{"title": "Someone else's page", "guest": "8", "by": "1",
		"connection": "5252", "status": "asked"}})
	time.Sleep(300 * time.Millisecond)

	priya := &http.Client{Jar: browser().Jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if code, _ := get(t, priya, srv.URL+"/r/"+token+"/connect/cn1"); code != http.StatusUnauthorized || len(f.started) != 0 {
		t.Fatalf("connecting without the code: %d %v", code, f.started)
	}
	post(t, priya, srv.URL+"/r/"+token+"/code", nil)
	code, body := post(t, priya, srv.URL+"/r/"+token+"/verify", url.Values{"code": {f.lastCode()}})
	if code != http.StatusSeeOther && code != 200 {
		t.Fatalf("verify: %d", code)
	}
	_, body = get(t, priya, srv.URL+"/r/"+token)
	if !strings.Contains(body, "Connect your accounts") || !strings.Contains(body, "Bean There&#39;s Facebook Page") || strings.Contains(body, "Someone else") || !strings.Contains(body, "/r/"+token+"/connect/cn1") {
		t.Fatalf("the page's connect requests: %s", body)
	}
	if code, _ := get(t, priya, srv.URL+"/r/"+token+"/connect/cn2"); code != http.StatusNotFound || len(f.started) != 0 {
		t.Fatalf("connecting another guest's request: %d %v", code, f.started)
	}
	res, err := priya.Get(srv.URL + "/r/" + token + "/connect/cn1")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "https://provider.example/authorize?state=h1_x" {
		t.Fatalf("connect: %d to %s", res.StatusCode, res.Header.Get("Location"))
	}
	if len(f.started) != 1 || f.started[0][0] != "5151" || f.started[0][1] != "/r/"+token || len(f.started[0][2]) < 16 {
		t.Fatalf("started %v", f.started)
	}
	cookie := ""
	for _, c := range res.Cookies() {
		if c.Name == "axiom_oauth_handoff" {
			cookie = c.Value
			if c.Path != "/api/v1/connectors/oauth/callback" || !c.HttpOnly {
				t.Errorf("the nonce cookie: %+v", c)
			}
		}
	}
	if cookie != f.started[0][2] {
		t.Fatalf("the cookie %q is not the nonce %q", cookie, f.started[0][2])
	}

	// Back from the network, signed in
	f.mu.Lock()
	f.signedIn = map[string]string{"5151": "Bean There"}
	f.mu.Unlock()
	_, body = get(t, priya, srv.URL+"/r/"+token+"?oauth=done")
	if !strings.Contains(body, "Connected. Thank you.") || !strings.Contains(body, "Connected as Bean There") || strings.Contains(body, "/connect/cn1") {
		t.Fatalf("after signing in: %s", body)
	}
	time.Sleep(300 * time.Millisecond)
	r, _, err := data.Get(args(), *f.deps, "apprConnect", "cn1")
	if err != nil || string(r["status"]) != `"connected"` || string(r["account"]) != `"Bean There"` {
		t.Fatalf("the request after signing in: %v %v", r, err)
	}
	if _, body := get(t, priya, srv.URL+"/r/"+token+"?oauth=access_denied"); !strings.Contains(body, "did not finish") {
		t.Errorf("a refused sign-in's message: %s", body)
	}
}

// A document shared with the guest is listed on their page, opens as a
// page to read or print and as a Word file, only with the code; one
// shared with someone else, revoked, or for another client is not.
func TestSharedDocument(t *testing.T) {
	f := setup(t)
	srv := f.serve()
	token := f.link("lnk1", map[string]any{"client": "bean"})
	doc := map[string]any{"format": 1, "doc": map[string]any{"type": "doc", "content": []any{
		map[string]any{"type": "heading", "attrs": map[string]any{"level": 1}, "content": []any{map[string]any{"type": "text", "text": "November in short"}}},
		map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "Followers grew <fast>."}}},
	}}}
	share := func(id string, v map[string]any) {
		base := map[string]any{"title": "Bean There, November 2026 report", "guests": []string{fmt.Sprint(guestID)}, "by": "1", "client": "bean",
			"entity": "docsPage", "record": "pg" + id, "doc": doc, "note": "Here is November.", "sharedAt": "2026-12-01T12:00:00Z", "revoked": false}
		for k, x := range v {
			base[k] = x
		}
		f.ok("record.create", id, map[string]any{"entity": "apprShare", "values": base})
	}
	share("sh1", nil)
	share("sh2", map[string]any{"title": "Someone else's report", "guests": []string{"8"}})
	share("sh3", map[string]any{"title": "A revoked report", "revoked": true})
	share("sh4", map[string]any{"title": "Another client's report", "client": "other"})
	time.Sleep(300 * time.Millisecond)

	priya := browser()
	if _, body := get(t, priya, srv.URL+"/r/"+token+"/s/sh1"); strings.Contains(body, "November in short") {
		t.Fatalf("a shared document without the code: %s", body)
	}
	if _, body := get(t, priya, srv.URL+"/r/"+token+"/s/sh1/docx"); strings.HasPrefix(body, "PK") || !strings.Contains(body, "Email me a code") {
		t.Fatalf("a Word file without the code: %.200s", body)
	}
	post(t, priya, srv.URL+"/r/"+token+"/code", nil)
	post(t, priya, srv.URL+"/r/"+token+"/verify", url.Values{"code": {f.lastCode()}})
	_, body := get(t, priya, srv.URL+"/r/"+token)
	if !strings.Contains(body, "Shared with you") || !strings.Contains(body, "Bean There, November 2026 report") || !strings.Contains(body, "Sent December 1, 2026") ||
		strings.Contains(body, "Someone else") || strings.Contains(body, "revoked") || strings.Contains(body, "Another client") {
		t.Fatalf("the page's shared documents: %s", body)
	}
	code, body := get(t, priya, srv.URL+"/r/"+token+"/s/sh1")
	if code != 200 || !strings.Contains(body, "<h1>November in short</h1>") || !strings.Contains(body, "Followers grew &lt;fast&gt;.") || !strings.Contains(body, "Here is November.") || !strings.Contains(body, "@media print") {
		t.Fatalf("the shared document (%d): %s", code, body)
	}
	for _, id := range []string{"sh2", "sh3", "sh4", "nope"} {
		if code, body := get(t, priya, srv.URL+"/r/"+token+"/s/"+id); code != http.StatusNotFound || strings.Contains(body, "November in short") {
			t.Errorf("%s opened (%d)", id, code)
		}
	}
	res, err := priya.Get(srv.URL + "/r/" + token + "/s/sh1/docx")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || !strings.HasPrefix(string(b), "PK") || !strings.Contains(res.Header.Get("Content-Disposition"), `filename="Bean There November 2026 report.docx"`) {
		t.Fatalf("the Word file: %d %q %d bytes", res.StatusCode, res.Header.Get("Content-Disposition"), len(b))
	}
}
