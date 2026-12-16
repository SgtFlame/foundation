package push_test

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/live/natsd"
	"github.com/SgtFlame/foundation/backend/features/notifications"
	"github.com/SgtFlame/foundation/backend/features/notifications/push"
	"github.com/SgtFlame/foundation/backend/features/notifications/push/pushtest"
)

type world struct {
	t       *testing.T
	svc     *pushtest.Service
	store   *push.Store
	deps    push.Deps
	key     *push.Key
	unread  map[string]bool
	now     time.Time
	srvHost string
}

func setup(t *testing.T) *world {
	t.Helper()
	ns := natsd.StartTest(t)
	svc, srv := pushtest.Start()
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	key, err := push.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	store, err := push.Open(ctx, ns.JS())
	if err != nil {
		t.Fatal(err)
	}
	w := &world{t: t, svc: svc, store: store, key: key, unread: map[string]bool{}, now: time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC), srvHost: u.Host}
	w.deps = push.Deps{
		JetStream: ns.JS,
		Key:       func(context.Context) (*push.Key, error) { return key, nil },
		Settings: func(context.Context) push.Settings {
			return push.Settings{Subject: "mailto:ops@example.com", AllowHosts: []string{u.Host}, TTL: 6 * time.Hour}
		},
		Unread: func(_ context.Context, _ uint64, record string) bool { return w.unread[record] },
		Now:    func() time.Time { return w.now },
	}
	return w
}

func (w *world) subscribe(user string) push.Subscription {
	w.t.Helper()
	sub := w.svc.Subscribe()
	if _, err := w.store.Subscribe(context.Background(), user, "test", sub); err != nil {
		w.t.Fatal(err)
	}
	return sub
}

func (w *world) deliver(p notifications.Push) bool {
	return push.Deliver(context.Background(), w.deps, w.store, p)
}

func mention(user, record string) notifications.Push {
	return notifications.Push{Tenant: 1, App: "nexus", Kind: "mention", Scope: "nexusSpace:s1", Title: "You were mentioned in #general",
		Body: strings.Repeat("a long message ", 30), Link: "workbench:nexusChannel/c1?message=m1", Key: "nexus:m1:mention",
		To: []notifications.PushTarget{{User: user, Record: record}}}
}

// TestWebPush: a push arrives encrypted, signed with the VAPID key for the
// service's origin, with its TTL; the body is a short line; a notification
// is pushed once however often it is handed on; a 410 drops the browser.
func TestWebPush(t *testing.T) {
	w := setup(t)
	sub := w.subscribe("7")
	w.unread["n1"] = true
	if retry := w.deliver(mention("7", "n1")); retry {
		t.Fatal("a push to a working service should not be retried")
	}
	got := w.svc.Pushes(sub)
	if len(got) != 1 {
		t.Fatalf("pushes = %d (refused %+v), want 1", len(got), w.svc.Refusals())
	}
	p := got[0]
	if p.TTL != 6*3600 || p.Urgency != "high" || p.Key != w.key.Public() {
		t.Fatalf("push headers = ttl %d urgency %q key %q", p.TTL, p.Urgency, p.Key)
	}
	var pl push.Payload
	if err := json.Unmarshal(p.Payload, &pl); err != nil {
		t.Fatal(err)
	}
	if pl.Title != "You were mentioned in #general" || pl.Tenant != "1" || pl.Link != "workbench:nexusChannel/c1?message=m1" || pl.Scope != "nexusSpace:s1" {
		t.Fatalf("payload = %+v", pl)
	}
	if n := len([]rune(pl.Body)); n > 120 || !strings.HasSuffix(pl.Body, "…") {
		t.Fatalf("body is %d characters (%q), want a short line", n, pl.Body)
	}

	// handed on again (a retried trigger, a second process): nothing new
	w.deliver(mention("7", "n1"))
	if n := len(w.svc.Pushes(sub)); n != 1 {
		t.Fatalf("pushes after a retry = %d, want 1", n)
	}

	// read meanwhile: not pushed
	w.unread["n2"] = false
	p2 := mention("7", "n2")
	p2.Key = "nexus:m2:mention"
	w.deliver(p2)
	if n := len(w.svc.Pushes(sub)); n != 1 {
		t.Fatalf("a read notification was pushed")
	}

	// the browser unsubscribed at its push service: 410 drops it
	w.svc.End(sub)
	w.unread["n3"] = true
	p3 := mention("7", "n3")
	p3.Key = "nexus:m3:mention"
	if retry := w.deliver(p3); retry {
		t.Fatal("a 410 is not retried")
	}
	if bs, _ := w.store.Browsers(context.Background(), "7"); len(bs) != 0 {
		t.Fatalf("browsers after a 410 = %d, want 0", len(bs))
	}
	if r := w.svc.Refusals(); len(r) != 1 || r[0].Status != 410 {
		t.Fatalf("refusals = %+v", r)
	}
}

// TestBusyServiceRetries: a 5xx asks for a retry, and the retry sends it.
func TestBusyServiceRetries(t *testing.T) {
	w := setup(t)
	sub := w.subscribe("7")
	w.unread["n1"] = true
	w.svc.Status = 503
	if !w.deliver(mention("7", "n1")) {
		t.Fatal("a busy service should be retried")
	}
	w.svc.Status = 0
	if w.deliver(mention("7", "n1")) {
		t.Fatal("the retry should go through")
	}
	if n := len(w.svc.Pushes(sub)); n != 1 {
		t.Fatalf("pushes = %d, want 1", n)
	}
}

// TestLevelsAndQuietHours: each space's level and the person's quiet hours
// decide what reaches their browsers.
func TestLevelsAndQuietHours(t *testing.T) {
	w := setup(t)
	ctx := context.Background()
	sub := w.subscribe("7")
	n := 0
	send := func(kind, scope string) bool {
		n++
		id := "x" + string(rune('a'+n))
		before := len(w.svc.Pushes(sub))
		w.deliver(notifications.Push{Tenant: 1, Kind: kind, Scope: scope, Title: "t", Key: "k:" + id, To: []notifications.PushTarget{{User: "7"}}})
		return len(w.svc.Pushes(sub)) > before
	}
	// default: Mentions and replies
	if !send("mention", "nexusSpace:a") || !send("dm", "nexusSpace:a") || !send("reply", "") {
		t.Fatal("mentions, replies and direct messages should push by default")
	}
	if send("message", "nexusSpace:a") {
		t.Fatal("every message should not push by default")
	}
	set := func(scope, level string) {
		if _, err := w.store.UpdatePrefs(ctx, "7", func(p *push.Prefs) { p.Levels[push.LevelKey(1, scope)] = level }); err != nil {
			t.Fatal(err)
		}
	}
	set("nexusSpace:a", push.LevelAll)
	if !send("message", "nexusSpace:a") {
		t.Fatal("All should push every message")
	}
	if send("message", "nexusSpace:b") {
		t.Fatal("All in one space should not reach another")
	}
	set("nexusSpace:b", push.LevelNothing)
	if send("mention", "nexusSpace:b") {
		t.Fatal("Nothing should push nothing")
	}
	// the same scope in another tenant keeps its own level
	before := len(w.svc.Pushes(sub))
	w.deliver(notifications.Push{Tenant: 2, Kind: "mention", Scope: "nexusSpace:b", Title: "t", Key: "k:other", To: []notifications.PushTarget{{User: "7"}}})
	if len(w.svc.Pushes(sub)) == before {
		t.Fatal("a level is per tenant")
	}
	set(push.DefaultScope, push.LevelNothing)
	if send("mention", "nexusSpace:c") || !send("message", "nexusSpace:a") {
		t.Fatal("the default applies only where no level is set")
	}

	// quiet hours 22:00 to 07:00 in Paris: 12:00 UTC is not quiet, 23:30 Paris is
	set(push.DefaultScope, push.LevelMentions)
	if _, err := w.store.UpdatePrefs(ctx, "7", func(p *push.Prefs) {
		p.Quiet = &push.Quiet{From: "22:00", To: "07:00", Zone: "Europe/Paris"}
	}); err != nil {
		t.Fatal(err)
	}
	if !send("mention", "nexusSpace:c") {
		t.Fatal("noon is not quiet")
	}
	w.now = time.Date(2026, 12, 16, 22, 30, 0, 0, time.UTC) // 23:30 in Paris
	if send("mention", "nexusSpace:c") {
		t.Fatal("quiet hours should hold pushes back")
	}
	w.now = time.Date(2026, 12, 17, 6, 30, 0, 0, time.UTC) // 07:30 in Paris
	if !send("mention", "nexusSpace:c") {
		t.Fatal("quiet hours end at 07:00")
	}
}

// TestOnlyPushServices: a subscription elsewhere than a browser's push
// service (or an allowed stand-in) is never posted to.
func TestOnlyPushServices(t *testing.T) {
	for _, c := range []struct {
		endpoint string
		ok       bool
	}{
		{"https://fcm.googleapis.com/fcm/send/abc", true},
		{"https://updates.push.services.mozilla.com/wpush/v2/abc", true},
		{"https://web.push.apple.com/abc", true},
		{"https://wns2-par02p.notify.windows.com/w/?token=abc", true},
		{"http://fcm.googleapis.com/fcm/send/abc", false},
		{"https://fcm.googleapis.com:8443/x", false},
		{"https://169.254.169.254/latest", false},
		{"https://evil.example/push.apple.com", false},
		{"https://notpush.apple.com.evil.example/x", false},
		{"http://127.0.0.1:9555/push/b1", false},
	} {
		if got := push.Allowed(c.endpoint, nil); got != c.ok {
			t.Errorf("Allowed(%q) = %v, want %v", c.endpoint, got, c.ok)
		}
	}
	if !push.Allowed("http://127.0.0.1:9555/push/b1", []string{"127.0.0.1:9555"}) {
		t.Error("an allowed stand-in host should be taken")
	}
}

// TestPublishOnce: the stream drops a push handed on twice, and the work
// queue's consumer sends it.
func TestPublishAndServe(t *testing.T) {
	w := setup(t)
	sub := w.subscribe("7")
	w.unread["n1"] = true
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	js := w.deps.JetStream()
	for range 2 {
		if err := push.Publish(ctx, js, mention("7", "n1")); err != nil {
			t.Fatal(err)
		}
	}
	go func() { _ = push.Serve(ctx, w.deps) }()
	deadline := time.Now().Add(10 * time.Second)
	for len(w.svc.Pushes(sub)) == 0 && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	time.Sleep(300 * time.Millisecond)
	if n := len(w.svc.Pushes(sub)); n != 1 {
		t.Fatalf("pushes = %d, want 1", n)
	}
}

// TestKeyRoundTrip: a key written out reads back the same.
func TestKeyRoundTrip(t *testing.T) {
	k, _ := push.NewKey()
	k2, err := push.ParseKey(k.Private())
	if err != nil || k2.Public() != k.Public() || len(k.Public()) != 87 {
		t.Fatalf("round trip: %v %q %q", err, k.Public(), k2.Public())
	}
}
