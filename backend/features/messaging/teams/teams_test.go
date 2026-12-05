package teams_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/logging"
	"github.com/SgtFlame/foundation/backend/features/messaging"
	"github.com/SgtFlame/foundation/backend/features/messaging/contracttest"
	"github.com/SgtFlame/foundation/backend/features/messaging/teams"
	"github.com/SgtFlame/foundation/backend/features/messaging/teams/botsim"
	"github.com/SgtFlame/foundation/backend/features/messaging/teams/teamssim"
)

const token = "graph-token"

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time      { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) Add(d time.Duration) { c.mu.Lock(); c.t = c.t.Add(d); c.mu.Unlock() }

func ctxFor(op string) adapter.Context {
	return adapter.Context{Context: context.Background(), Contract: messaging.ContractRef, Operation: op, Connection: "c1", Log: logging.In("teams-test"),
		Args: features.ServiceArgs{Ctx: context.Background(), Principal: features.Principal{TenantID: 1}}}
}

func conn(tok, secret string) adapter.Connection {
	raw, _ := json.Marshal(map[string]string{"accessToken": tok, "team": teamssim.Team, "hookSecret": secret})
	return adapter.Connection{ID: "c1", Type: teams.TypeID, Tenant: 1, Settings: raw}
}

func graph(t *testing.T, c *clock) (*teamssim.Server, *httptest.Server) {
	t.Helper()
	sim := teamssim.New(teamssim.Options{Token: token, Now: c.Now})
	srv := httptest.NewServer(sim)
	t.Cleanup(srv.Close)
	sim.SetBase(srv.URL)
	return sim, srv
}

func options(srv *httptest.Server, c *clock) teams.Options {
	return teams.Options{Base: srv.URL + "/v1.0", Now: c.Now}
}

func caller(t *testing.T, o teams.Options, tok string) contracttest.Caller {
	t.Helper()
	sess, err := teams.Impl(o).Open(ctxFor(""), conn(tok, ""))
	if err != nil {
		t.Fatal(err)
	}
	return func(op string, args any) (json.RawMessage, error) {
		raw, _ := json.Marshal(args)
		return sess.Call(ctxFor(op), op, raw)
	}
}

func code(err error) string {
	if e := connectors.AsError(err); e != nil {
		return e.Code
	}
	return ""
}

// chat.teams passes the chat.messaging suite against the pretend Graph:
// keyed posts found again among the account's own, replies under their
// thread, changes since a digest cursor, reactions by name, files by
// their upload's GUID and idempotent soft deletes.
func TestContractSuite(t *testing.T) {
	c := &clock{t: time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)}
	sim, srv := graph(t, c)
	sim.Post(teamssim.Dana, teamssim.General, "Morning all", "")
	contracttest.Run(t, caller(t, options(srv, c), token), contracttest.Options{Self: teamssim.Me, Expire: func() error {
		c.Add(teams.CursorAge + time.Hour)
		return nil
	}})
}

// A team channel is a posts channel (forge 26k-4a): a post's subject goes
// out with it, comes back in the list and from outside, and an edit keeps
// or changes it.
func TestPostsSubjects(t *testing.T) {
	c := &clock{t: time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)}
	sim, srv := graph(t, c)
	call := caller(t, options(srv, c), token)
	contracttest.RunStyles(t, call, contracttest.StyleOptions{Posts: teamssim.Random})
	sim.PostTopic(teamssim.Dana, teamssim.General, "Field trip", "The field trip is on Friday")
	raw, err := call("messages.list", map[string]any{"channel": teamssim.General})
	if err != nil {
		t.Fatal(err)
	}
	var l struct{ Messages []messaging.Message }
	_ = json.Unmarshal(raw, &l)
	if len(l.Messages) != 1 || l.Messages[0].Subject != "Field trip" {
		t.Errorf("the outside post is listed as %+v, want its subject", l.Messages)
	}
}

func TestTypePassesTheChecks(t *testing.T) {
	if ps := connectors.CheckType(teams.Type(), func(ref string) (connectors.Contract, bool) {
		if ref == messaging.ContractRef {
			return messaging.Contract(), true
		}
		return connectors.Contract{}, false
	}); len(ps) > 0 {
		t.Fatal(ps)
	}
}

// Channels and chats, mentions both ways, chats without threads, Graph's
// refusals: a bad token is auth, a 429 rateLimited with its Retry-After,
// someone else's message invalid (not the sign-in failing).
func TestChannelsTextAndErrors(t *testing.T) {
	c := &clock{t: time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)}
	sim, srv := graph(t, c)
	o := options(srv, c)
	if _, err := caller(t, o, "wrong")("check", map[string]any{}); code(err) != connectors.CodeAuth {
		t.Fatalf("a bad token: %v", err)
	}
	call := caller(t, o, token)
	raw, err := call("channels.list", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	var chans struct{ Channels []messaging.Channel }
	_ = json.Unmarshal(raw, &chans)
	kinds := map[string]string{}
	for _, ch := range chans.Channels {
		kinds[ch.ID] = ch.Kind + ":" + ch.Name
	}
	if kinds[teamssim.General] != "channel:General" || kinds[teamssim.Secret] != "private:Secret" || kinds[teamssim.DanaChat] != "direct:Dana" || kinds[teamssim.GroupChat] != "group:Launch" {
		t.Fatalf("channels: %v", kinds)
	}

	// A mention goes out as <at> named from the members, and comes back
	var m messaging.Message
	raw, err = call("message.post", map[string]any{"channel": teamssim.General, "key": "k-mention", "text": "@" + teamssim.Dana + " see [the plan](https://example.com/plan) & more"})
	if err != nil {
		t.Fatal(err)
	}
	_ = json.Unmarshal(raw, &m)
	if m.Text != "@"+teamssim.Dana+" see [the plan](https://example.com/plan) & more" || len(m.Mentions) != 1 || m.Mentions[0] != teamssim.Dana {
		t.Fatalf("the mention: %+v", m)
	}
	stored := sim.Messages(teamssim.General)
	if body := stored[len(stored)-1].Content; !strings.Contains(body, `<at id="0">Dana</at>`) || !strings.Contains(body, `<a href="https://example.com/plan">the plan</a>`) || !strings.Contains(body, "&amp; more") {
		t.Fatalf("the body Graph got: %s", body)
	}

	// A chat takes posts but no threads
	raw, err = call("message.post", map[string]any{"channel": teamssim.DanaChat, "key": "k-chat", "text": "Lunch?"})
	if err != nil {
		t.Fatal(err)
	}
	_ = json.Unmarshal(raw, &m)
	if _, err := call("message.post", map[string]any{"channel": teamssim.DanaChat, "key": "k-chat-2", "text": "x", "thread": m.ID}); code(err) != connectors.CodeInvalid {
		t.Fatalf("a thread in a chat: %v", err)
	}
	raw, _ = call("messages.list", map[string]any{"channel": teamssim.DanaChat})
	if !strings.Contains(string(raw), `"text":"Lunch?"`) {
		t.Fatalf("the chat: %s", raw)
	}

	// Someone else's message
	dana := sim.Post(teamssim.Dana, teamssim.Random, "mine", "")
	if _, err := call("message.edit", map[string]any{"channel": teamssim.Random, "id": dana, "text": "x"}); code(err) != connectors.CodeInvalid {
		t.Fatalf("editing Dana's message: %v", err)
	}
	if _, err := call("message.delete", map[string]any{"channel": teamssim.Random, "id": dana}); code(err) != connectors.CodeInvalid {
		t.Fatalf("deleting Dana's message: %v", err)
	}

	// A 429
	sim.FailNext(429, 7)
	_, err = call("messages.list", map[string]any{"channel": teamssim.Random})
	if e := connectors.AsError(err); e == nil || e.Code != connectors.CodeRateLimited || e.RetryAfterMs != 7000 {
		t.Fatalf("a 429: %+v", e)
	}
}

func TestText(t *testing.T) {
	text, key := teams.FromTeams(`<p>Hi <at id="0">Lee</at>,</p><p>see <a href="https://x.example/a">https://x.example/a</a> &lt;now&gt;</p><span data-axiom-key="k1"></span>`, "html", nil)
	if text != "Hi @Lee,\nsee https://x.example/a <now>" || key != "k1" {
		t.Fatalf("%q %q", text, key)
	}
	body, mentions := teams.ToTeams("line one\nline <two>", nil)
	if body != "line one<br>line &lt;two&gt;" || len(mentions) != 0 {
		t.Fatal(body)
	}
	if !teams.TeamChannel(teamssim.General) || teams.TeamChannel(teamssim.DanaChat) || teams.TeamChannel(teamssim.GroupChat) {
		t.Fatal("team channels")
	}
}

// hookSite is a hook URL served by the type itself: Graph's checks go to
// the Challenger, notifications to the Receiver with the kept secret.
type hookSite struct {
	mu     sync.Mutex
	secret string
	events []adapter.Event
	bodies [][]byte
	errs   []error
	srv    *httptest.Server
}

func hookFor(t *testing.T, impl adapter.Impl, c *clock) *hookSite {
	h := &hookSite{}
	h.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		cb := adapter.Callback{Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, Header: r.Header, Body: body, ReceivedAt: c.Now()}
		if a, ok := impl.Challenge.Challenge(cb); ok {
			w.Header().Set("Content-Type", a.ContentType)
			_, _ = io.WriteString(w, a.Body)
			return
		}
		h.mu.Lock()
		secret := h.secret
		h.mu.Unlock()
		evs, err := impl.Receive.Receive(ctxFor(""), conn(token, secret), cb)
		h.mu.Lock()
		h.events = append(h.events, evs...)
		h.bodies = append(h.bodies, body)
		if err != nil {
			h.errs = append(h.errs, err)
		}
		h.mu.Unlock()
		w.WriteHeader(http.StatusAccepted)
	}))
	t.Cleanup(h.srv.Close)
	return h
}

func (h *hookSite) names() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []string
	for _, e := range h.events {
		out = append(out, e.Name)
	}
	return out
}

func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

var everything = []string{"messagePosted", "messageEdited", "messageDeleted", "reactionChanged", "channelChanged"}

// The Registrar subscribes to each channel, the chats and the channel
// list once Graph's check of the URL (and its lifecycle URL) is answered,
// asking for a renewal 15 minutes before the hour runs out; every change
// comes through the hook as chat.messaging's event, once however often
// Graph sends it; renewals extend the same subscriptions; one Graph drops
// is made again by the next renewal, one it removes by its lifecycle
// notification; reauthorizationRequired reauthorizes; a wrong clientState
// is refused; Unregister removes them all.
func TestPush(t *testing.T) {
	c := &clock{t: time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)}
	sim, srv := graph(t, c)
	o := options(srv, c)
	impl := teams.Impl(o)
	h := hookFor(t, impl, c)
	hook := h.srv.URL + "/hooks/cx/h1"

	reg, secret, err := impl.Register.Register(ctxFor(""), conn(token, ""), hook, everything)
	if err != nil || secret == "" {
		t.Fatalf("register: %v", err)
	}
	h.mu.Lock()
	h.secret = secret
	h.mu.Unlock()
	subs := sim.Subscriptions()
	resources := map[string]bool{}
	for _, s := range subs {
		resources[s.Resource] = true
		if s.ClientState != secret || s.URL != hook || s.LifecycleURL != teams.LifecycleURL(hook) {
			t.Fatalf("subscription %+v", s)
		}
	}
	for _, want := range []string{"/teams/" + teamssim.Team + "/channels/" + teamssim.General + "/messages", "/teams/" + teamssim.Team + "/channels/" + teamssim.Secret + "/messages",
		"/users/" + teamssim.Me + "/chats/getAllMessages", "/teams/" + teamssim.Team + "/channels"} {
		if !resources[want] {
			t.Fatalf("no subscription to %s: %v", want, resources)
		}
	}
	if len(subs) != 5 {
		t.Fatalf("%d subscriptions", len(subs))
	}
	if !reg.ExpiresAt.Equal(c.Now().Add(teams.DefaultSubscriptionTTL)) || !reg.RenewAt.Equal(reg.ExpiresAt.Add(-teams.DefaultRenewBefore)) {
		t.Fatalf("expires %v, renews %v", reg.ExpiresAt, reg.RenewAt)
	}

	// Every change comes through the hook
	first := sim.Post(teamssim.Dana, teamssim.General, "Standup at 10", "")
	reply := sim.Post(teamssim.Lee, teamssim.General, "Works for me", first)
	sim.Edit(teamssim.General, first, "Standup at 10:30")
	c.Add(time.Minute) // a reaction a minute after the edit
	sim.React(teamssim.Lee, teamssim.General, first, "👍", true)
	sim.Post(teamssim.Dana, teamssim.DanaChat, "Lunch?", "")
	sim.Delete(teamssim.General, reply)
	until(t, "six events", func() bool { return len(h.names()) == 6 })
	if got := strings.Join(h.names(), ","); got != "messagePosted,messagePosted,messageEdited,reactionChanged,messagePosted,messageDeleted" {
		t.Fatalf("events: %s (errors %v)", got, h.errs)
	}
	h.mu.Lock()
	evs := append([]adapter.Event(nil), h.events...)
	bodies := append([][]byte(nil), h.bodies...)
	h.mu.Unlock()
	var p struct {
		Channel string
		Message messaging.Message
		Emoji   string
		User    string
	}
	_ = json.Unmarshal(evs[1].Payload, &p)
	if p.Channel != teamssim.General || p.Message.Thread != first || p.Message.ID != first+"_"+reply || p.Message.Author.Name != "Lee" {
		t.Fatalf("the reply: %+v", p)
	}
	_ = json.Unmarshal(evs[2].Payload, &p)
	if p.Message.Text != "Standup at 10:30" || p.Message.Edited == "" {
		t.Fatalf("the edit: %+v", p)
	}
	_ = json.Unmarshal(evs[3].Payload, &p)
	if p.Emoji != "thumbsup" || p.User != teamssim.Lee {
		t.Fatalf("the reaction: %+v", p)
	}
	_ = json.Unmarshal(evs[4].Payload, &p)
	if p.Channel != teamssim.DanaChat || p.Message.Text != "Lunch?" {
		t.Fatalf("the chat message: %+v", p)
	}
	for _, e := range evs {
		if strings.ContainsAny(e.ID, ".:* >") {
			t.Fatalf("an event id is not one subject token: %s", e.ID)
		}
	}
	// The same notification again is the same event
	for _, i := range []int{4, 5} {
		again, err := impl.Receive.Receive(ctxFor(""), conn(token, secret), adapter.Callback{Method: "POST", Path: "/hooks/cx/h1", Body: bodies[i], ReceivedAt: c.Now().Add(time.Minute)})
		if err != nil || len(again) != 1 || again[0].ID != evs[i].ID {
			t.Fatalf("notification %d again: %+v %v", i, again, err)
		}
	}
	if _, err := impl.Receive.Receive(ctxFor(""), conn(token, "other"), adapter.Callback{Method: "POST", Body: bodies[0]}); code(err) != connectors.CodeAuth {
		t.Fatalf("a wrong clientState: %v", err)
	}

	// Renewal 45 minutes on, asked twice: the same subscriptions, extended
	c.Add(45 * time.Minute)
	before := len(sim.Requests())
	reg2, changed, err := impl.Register.Update(ctxFor(""), conn(token, secret), reg, hook, everything)
	if err != nil || changed != "" {
		t.Fatalf("update: %q %v", changed, err)
	}
	if _, _, err := impl.Register.Update(ctxFor(""), conn(token, secret), reg2, hook, everything); err != nil {
		t.Fatal(err)
	}
	after := sim.Subscriptions()
	if len(after) != 5 {
		t.Fatalf("%d subscriptions after renewal", len(after))
	}
	for i := range after {
		if after[i].ID != subs[i].ID || !after[i].Expires.After(subs[i].Expires) {
			t.Fatalf("not renewed in place: %+v then %+v", subs[i], after[i])
		}
	}
	for _, r := range sim.Requests()[before:] {
		if r == "POST /subscriptions" {
			t.Fatal("a renewal made a subscription")
		}
	}
	if !reg2.RenewAt.After(reg.RenewAt) {
		t.Fatalf("renews at %v then %v", reg.RenewAt, reg2.RenewAt)
	}

	// Dropped silently: the next renewal makes it again, once
	sim.Drop(after[0].ID)
	reg3, _, err := impl.Register.Update(ctxFor(""), conn(token, secret), reg2, hook, everything)
	if err != nil || len(sim.Subscriptions()) != 5 {
		t.Fatalf("after a drop: %d, %v", len(sim.Subscriptions()), err)
	}
	// Removed with its lifecycle notification: made again at once
	gone := sim.Subscriptions()[1]
	sim.Remove(gone.ID)
	until(t, "the removed subscription made again", func() bool {
		for _, s := range sim.Subscriptions() {
			if s.Resource == gone.Resource && s.ID != gone.ID {
				return true
			}
		}
		return false
	})
	if n := len(sim.Subscriptions()); n != 5 {
		t.Fatalf("%d subscriptions after a removal", n)
	}
	// Reauthorization
	keep := sim.Subscriptions()[2]
	sim.Lifecycle(keep.ID, "reauthorizationRequired")
	until(t, "the reauthorization", func() bool {
		for _, s := range sim.Subscriptions() {
			if s.ID == keep.ID {
				return s.Reauthorized == 1
			}
		}
		return false
	})
	sim.Lifecycle(keep.ID, "missed")
	h.mu.Lock()
	errs := h.errs
	h.mu.Unlock()
	if len(errs) != 0 {
		t.Fatalf("hook errors: %v", errs)
	}
	// A new channel: channelChanged, and the next renewal follows it
	nc := sim.AddChannel("Design")
	until(t, "channelChanged", func() bool { n := h.names(); return len(n) > 0 && n[len(n)-1] == "channelChanged" })
	reg4, _, err := impl.Register.Update(ctxFor(""), conn(token, secret), reg3, hook, everything)
	if err != nil || len(sim.Subscriptions()) != 6 {
		t.Fatalf("after a new channel: %d, %v", len(sim.Subscriptions()), err)
	}
	_ = nc

	// Unregister removes them all
	if err := impl.Register.Unregister(ctxFor(""), conn(token, secret), reg4); err != nil || len(sim.Subscriptions()) != 0 {
		t.Fatalf("unregister: %d left, %v", len(sim.Subscriptions()), err)
	}
}

// A subscription asked to last past Graph's hour is refused, and those
// already made are removed.
func TestPushRefused(t *testing.T) {
	c := &clock{t: time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)}
	sim, srv := graph(t, c)
	o := options(srv, c)
	o.SubscriptionTTL = 2 * time.Hour
	impl := teams.Impl(o)
	h := hookFor(t, impl, c)
	if _, _, err := impl.Register.Register(ctxFor(""), conn(token, ""), h.srv.URL+"/hooks/cx/h1", everything); err == nil || len(sim.Subscriptions()) != 0 {
		t.Fatalf("too long: %v, %d left", err, len(sim.Subscriptions()))
	}
	// Only channelChanged: the channel list alone
	o.SubscriptionTTL = 0
	impl = teams.Impl(o)
	if _, _, err := impl.Register.Register(ctxFor(""), conn(token, ""), h.srv.URL+"/hooks/cx/h1", []string{"channelChanged"}); err != nil || len(sim.Subscriptions()) != 1 {
		t.Fatalf("channels only: %v, %d", err, len(sim.Subscriptions()))
	}
}

// botConn is a connection with the Azure Bot set (forge 26j-3d).
func botConn(tok string) adapter.Connection {
	raw, _ := json.Marshal(map[string]string{"accessToken": tok, "team": teamssim.Team, "hookSecret": "hs", "botAppId": botsim.AppID, "botAppPassword": botsim.Password,
		"hookUrl": "https://axiom.example.com/hooks/cx/h-teams"})
	return adapter.Connection{ID: "c1", Type: teams.TypeID, Tenant: 1, Settings: raw}
}

func botFramework(t *testing.T) *botsim.Server {
	t.Helper()
	bf := botsim.New()
	srv := httptest.NewServer(bf)
	t.Cleanup(srv.Close)
	bf.SetBase(srv.URL)
	return bf
}

func botOptions(srv *httptest.Server, c *clock, bf *botsim.Server) teams.Options {
	o := options(srv, c)
	o.BotOpenID, o.BotToken, o.BotServiceURL = bf.OpenID(), bf.Token(), bf.ServiceURL()
	return o
}

func activity(t *testing.T, o teams.Options, tok string, a botsim.Activity) ([]adapter.Event, error) {
	t.Helper()
	raw, _ := json.Marshal(a)
	h := http.Header{}
	h.Set("Authorization", "Bearer "+tok)
	return teams.Impl(o).Receive.Receive(ctxFor(""), botConn(token), adapter.Callback{Method: http.MethodPost, Header: h, Body: raw, ReceivedAt: time.Now()})
}

// The bot's parts (forge 26j-3d): the app package (its manifest a golden
// file, the zip holding the icons), joining a standard channel but not a
// private one or a chat, a keyed direct message as the bot's one on one
// conversation, buttons as an Adaptive Card in a thread, a Submit press
// verified and raised as actionChosen once, and a channel message
// mentioning the bot raised with botMentioned and Graph's own event id.
// A connection without a bot answers notSupported.
func TestBot(t *testing.T) {
	c := &clock{t: time.Now()}
	sim, srv := graph(t, c)
	bf := botFramework(t)
	o := botOptions(srv, c, bf)
	if _, err := caller(t, o, token)("bot.install", map[string]any{}); code(err) != connectors.CodeNotSupported {
		t.Fatalf("bot.install without a bot: %v", err)
	}
	sess, err := teams.Impl(o).Open(ctxFor(""), botConn(token))
	if err != nil {
		t.Fatal(err)
	}
	call := func(op string, args any) (json.RawMessage, error) {
		raw, _ := json.Marshal(args)
		return sess.Call(ctxFor(op), op, raw)
	}
	in, plan := contracttest.RunBot(t, call, contracttest.BotOptions{Public: teamssim.Random, Private: teamssim.Secret, Member: teamssim.Lee, Install: messaging.InstallPackage})
	contracttest.Golden(t, "manifest.json", teams.Manifest(botsim.AppID, "https://axiom.example.com"))
	zipped, _ := base64.StdEncoding.DecodeString(in.Data)
	zr, err := zip.NewReader(bytes.NewReader(zipped), int64(len(zipped)))
	if err != nil || len(zr.File) != 3 || zr.File[0].Name != "manifest.json" || zr.File[1].Name != "color.png" || zr.File[2].Name != "outline.png" {
		t.Fatalf("the package: %v %v", zr, err)
	}
	if !bytes.Equal(zipped, teams.Package(botsim.AppID, "https://axiom.example.com")) {
		t.Fatal("the package is not the same each time")
	}
	if _, err := call("channel.join", map[string]any{"channel": teamssim.GroupChat}); code(err) != connectors.CodeInvalid {
		t.Fatalf("joining a chat: %v", err)
	}
	if plan.Author.ID != botsim.AppID || len(bf.Posts) != 2 || bf.Posts[0].Conversation != "a:1on1-"+teamssim.Lee || bf.Tokens() != 1 {
		t.Fatalf("the bot's posts: %+v (%d tokens)", bf.Posts, bf.Tokens())
	}
	card := bf.Posts[1].Activity["attachments"].([]any)[0].(map[string]any)
	if card["contentType"] != "application/vnd.microsoft.card.adaptive" || !strings.Contains(mustJSON(card), `"axiomKey":"plan-suite-1"`) || !strings.Contains(mustJSON(card), `"style":"positive"`) {
		t.Fatalf("the card: %s", mustJSON(card))
	}
	// a card in a thread goes to the thread's reply chain
	root := sim.Post(teamssim.Dana, teamssim.General, "@Axiom post the notes", "")
	raw, err := call("message.post", map[string]any{"channel": teamssim.General, "thread": root, "key": "plan-2", "text": "The plan", "actions": []any{map[string]any{"id": "confirm", "label": "Confirm"}}})
	if err != nil {
		t.Fatal(err)
	}
	var threaded messaging.Message
	_ = json.Unmarshal(raw, &threaded)
	last := bf.Posts[len(bf.Posts)-1]
	if last.Conversation != teamssim.General+";messageid="+root || threaded.Thread != root || threaded.ID != root+"_"+last.ID {
		t.Fatalf("the threaded card: %+v in %s", threaded, last.Conversation)
	}

	// Dana presses Confirm on it
	press := bf.Submit("1790000000500", teamssim.General, root, last.ID, teamssim.Dana, map[string]any{"axiomAction": "confirm"})
	var ids []string
	for i := 0; i < 2; i++ {
		evs, err := activity(t, o, bf.Sign(botsim.Claims{}), press)
		if err != nil || len(evs) != 1 || evs[0].Name != "actionChosen" {
			t.Fatalf("the press: %v %v", evs, err)
		}
		var p map[string]any
		_ = json.Unmarshal(evs[0].Payload, &p)
		if p["action"] != "confirm" || p["user"] != teamssim.Dana || p["message"] != threaded.ID || p["thread"] != root || p["channel"] != teamssim.General {
			t.Fatalf("the press: %s", evs[0].Payload)
		}
		ids = append(ids, evs[0].ID)
	}
	if ids[0] != ids[1] {
		t.Fatalf("one press, two ids: %v", ids)
	}
	// a mention of the bot, and Graph's notification of the same message, are one event
	msg := bf.Message(root, teamssim.General, "", teamssim.Dana, "Dana", "summarize", true)
	evs, err := activity(t, o, bf.Sign(botsim.Claims{}), msg)
	if err != nil || len(evs) != 1 || evs[0].Name != "messagePosted" {
		t.Fatalf("the mention: %v %v", evs, err)
	}
	var p struct{ Message messaging.Message }
	_ = json.Unmarshal(evs[0].Payload, &p)
	if !p.Message.BotMentioned || p.Message.Text != "@Axiom summarize" || p.Message.Author.ID != teamssim.Dana || p.Message.ID != root {
		t.Fatalf("the mention: %s", evs[0].Payload)
	}
	h := http.Header{}
	h.Set("Content-Type", "application/json")
	gbody := []byte(`{"value":[{"subscriptionId":"s1","changeType":"created","clientState":"hs","resource":"teams('` + teamssim.Team + `')/channels('` + teamssim.General + `')/messages('` + root + `')","resourceData":{"id":"` + root + `"}}]}`)
	gevs, err := teams.Impl(o).Receive.Receive(ctxFor(""), botConn(token), adapter.Callback{Method: http.MethodPost, Header: h, Body: gbody, ReceivedAt: time.Now()})
	if err != nil || len(gevs) != 1 || gevs[0].ID != evs[0].ID {
		t.Fatalf("Graph's event for the same message: %v %v (the bot's %s)", gevs, err, evs[0].ID)
	}
}

func mustJSON(v any) string {
	raw, _ := json.Marshal(v)
	return string(raw)
}

// Bot Framework's tokens (forge 26j-3d): a valid one passes; an expired
// one, one for another bot, one signed with an unpublished key, one for
// another service URL and none at all are refused as auth.
func TestBotFrameworkJWT(t *testing.T) {
	c := &clock{t: time.Now()}
	_, srv := graph(t, c)
	bf := botFramework(t)
	o := botOptions(srv, c, bf)
	msg := bf.Message("1790000000600", teamssim.General, "", teamssim.Dana, "Dana", "hello", false)
	if evs, err := activity(t, o, bf.Sign(botsim.Claims{}), msg); err != nil || len(evs) != 1 {
		t.Fatalf("a valid token: %v %v", evs, err)
	}
	for name, tok := range map[string]string{
		"expired":           bf.Sign(botsim.Claims{Expires: time.Now().Add(-10 * time.Minute)}),
		"wrong audience":    bf.Sign(botsim.Claims{Audience: "another-bot"}),
		"unpublished key":   bf.Sign(botsim.Claims{Other: true}),
		"other service URL": bf.Sign(botsim.Claims{ServiceURL: "https://elsewhere.example.com/"}),
		"not a token":       "x.y.z",
	} {
		if _, err := activity(t, o, tok, msg); code(err) != connectors.CodeAuth {
			t.Fatalf("%s: %v", name, err)
		}
	}
}
