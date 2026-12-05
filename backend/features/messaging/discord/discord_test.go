package discord_test

import (
	"context"
	"encoding/json"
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
	"github.com/SgtFlame/foundation/backend/features/messaging/discord"
	"github.com/SgtFlame/foundation/backend/features/messaging/discord/discordsim"
)

const token = "bot-token"

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time      { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) Add(d time.Duration) { c.mu.Lock(); c.t = c.t.Add(d); c.mu.Unlock() }

func ctxFor(ctx context.Context, op string) adapter.Context {
	return adapter.Context{Context: ctx, Contract: messaging.ContractRef, Operation: op, Connection: "c1", Log: logging.In("discord-test"),
		Args: features.ServiceArgs{Ctx: ctx, Principal: features.Principal{TenantID: 1}}}
}

func guild(t *testing.T, o discordsim.Options) (*discordsim.Server, *httptest.Server) {
	t.Helper()
	if o.Token == "" {
		o.Token = token
	}
	sim := discordsim.New(o)
	srv := httptest.NewServer(sim)
	t.Cleanup(srv.Close)
	sim.SetBase(srv.URL)
	return sim, srv
}

func session(t *testing.T, srv *httptest.Server, o discord.Options, tok string) *discord.Session {
	t.Helper()
	o.Base = srv.URL + "/api/v10"
	raw, _ := json.Marshal(map[string]string{"botToken": tok, "guild": discordsim.Guild})
	x, err := discord.Open(adapter.Connection{ID: "c1", Type: discord.TypeID, Tenant: 1, Settings: raw}, o)
	if err != nil {
		t.Fatal(err)
	}
	return x
}

func caller(x *discord.Session) contracttest.Caller {
	return func(op string, args any) (json.RawMessage, error) {
		raw, _ := json.Marshal(args)
		return x.Call(ctxFor(context.Background(), op), op, raw)
	}
}

func code(err error) string {
	if e := connectors.AsError(err); e != nil {
		return e.Code
	}
	return ""
}

// chat.discord passes the chat.messaging suite against the pretend guild:
// keyed posts by nonce, threads made from their first message, changes
// since a digest cursor, reactions by emoji name, files by upload URL and
// idempotent deletes.
func TestContractSuite(t *testing.T) {
	c := &clock{t: time.Now()}
	sim, srv := guild(t, discordsim.Options{})
	sim.Post(discordsim.Dana, discordsim.General, "Morning all", "")
	contracttest.Run(t, caller(session(t, srv, discord.Options{Now: c.Now}, token)), contracttest.Options{Self: discordsim.Bot, Expire: func() error {
		c.Add(discord.CursorAge + time.Hour)
		return nil
	}})
}

// A Discord forum is a forum channel (forge 26k-4a): a topic is a thread
// named by its subject with its tags; its replies are the thread's other
// messages; renaming the thread at Discord edits the topic.
func TestForums(t *testing.T) {
	c := &clock{t: time.Now()}
	sim, srv := guild(t, discordsim.Options{Heartbeat: 100 * time.Millisecond})
	call := caller(session(t, srv, discord.Options{Now: c.Now}, token))
	contracttest.RunStyles(t, call, contracttest.StyleOptions{Forum: discordsim.Forum, Tag: "biology"})

	// posting the same topic again gives it back
	var a, b messaging.Message
	for _, into := range []*messaging.Message{&a, &b} {
		raw, err := call("message.post", map[string]any{"channel": discordsim.Forum, "key": "k-again", "text": "Same", "subject": "Again"})
		if err != nil {
			t.Fatal(err)
		}
		_ = json.Unmarshal(raw, into)
	}
	if a.ID != b.ID || a.Key != "k-again" {
		t.Errorf("posting a topic twice gave %s and %s", a.ID, b.ID)
	}
	raw, _ := call("messages.list", map[string]any{"channel": discordsim.Forum})
	var l struct {
		Messages []messaging.Message
		Cursor   string
	}
	_ = json.Unmarshal(raw, &l)

	// someone at Discord starts a topic and replies: both come over the
	// Gateway, the topic with its subject and tags, the reply in its thread
	x := session(t, srv, discord.Options{Gateway: strings.Replace(srv.URL, "http", "ws", 1) + "/gateway"}, token)
	w := watch(x, nil)
	t.Cleanup(func() { w.stop() })
	until(t, "the connection", func() bool { return sim.Open() == 1 })
	time.Sleep(100 * time.Millisecond) // READY
	topic := sim.PostTopic(discordsim.Dana, discordsim.Forum, "Fractions", "How do I add 1/2 and 1/3?", "maths", "art")
	reply := sim.Post(discordsim.Lee, discordsim.Forum, "Find a common denominator", topic)
	until(t, "the topic and its reply", func() bool { return len(w.names()) == 2 })
	var p0, p1 struct {
		Channel string
		Message messaging.Message
	}
	w.mu.Lock()
	_ = json.Unmarshal(w.events[0].Payload, &p0)
	_ = json.Unmarshal(w.events[1].Payload, &p1)
	w.mu.Unlock()
	if p0.Channel != discordsim.Forum || p0.Message.ID != topic || p0.Message.Thread != "" || p0.Message.Subject != "Fractions" || len(p0.Message.Tags) != 1 || p0.Message.Tags[0] != "maths" {
		t.Errorf("the topic came as %+v in %s", p0.Message, p0.Channel)
	}
	if p1.Message.ID != reply || p1.Message.Thread != topic || p1.Message.Subject != "" {
		t.Errorf("the reply came as %+v", p1.Message)
	}
	// the cursor sees the new topic; listing the thread gives only the reply
	raw, _ = call("messages.list", map[string]any{"channel": discordsim.Forum, "since": l.Cursor})
	var since struct{ Messages []messaging.Message }
	_ = json.Unmarshal(raw, &since)
	if len(since.Messages) != 1 || since.Messages[0].ID != topic || since.Messages[0].Replies != 1 {
		t.Errorf("the changes since give %+v, want the new topic with one reply", since.Messages)
	}
	raw, _ = call("messages.list", map[string]any{"channel": discordsim.Forum, "thread": topic})
	var th struct{ Messages []messaging.Message }
	_ = json.Unmarshal(raw, &th)
	if len(th.Messages) != 1 || th.Messages[0].ID != reply {
		t.Errorf("the topic's thread lists %+v, want only the reply", th.Messages)
	}
	// renaming our own topic edits it, over the Gateway too
	if _, err := call("message.edit", map[string]any{"channel": discordsim.Forum, "id": a.ID, "text": "Same", "subject": "Again, renamed"}); err != nil {
		t.Fatal(err)
	}
	if got := sim.Thread(a.ID).Name; got != "Again, renamed" {
		t.Errorf("the thread is named %q after the edit", got)
	}
	until(t, "the rename's edit", func() bool {
		for _, n := range w.names() {
			if strings.HasPrefix(n, "messageEdited:t-"+a.ID) {
				return true
			}
		}
		return false
	})
}

func TestTypePassesTheChecks(t *testing.T) {
	if ps := connectors.CheckType(discord.Type(), func(ref string) (connectors.Contract, bool) {
		if ref == messaging.ContractRef {
			return messaging.Contract(), true
		}
		return connectors.Contract{}, false
	}); len(ps) > 0 {
		t.Fatal(ps)
	}
}

// Discord's refusals: a bad token is auth; a 429 is rateLimited with its
// retry_after; an exhausted bucket far from its reset is rateLimited
// without asking; editing someone else's message is invalid; a private
// channel is listed as one.
func TestErrorsAndLimits(t *testing.T) {
	sim, srv := guild(t, discordsim.Options{})
	if _, err := caller(session(t, srv, discord.Options{}, "wrong"))("check", map[string]any{}); code(err) != connectors.CodeAuth {
		t.Fatalf("a bad token: %v", err)
	}
	x := session(t, srv, discord.Options{MaxWait: 100 * time.Millisecond}, token)
	call := caller(x)
	route := "POST /channels/{id}/messages"
	sim.Fail(route, 1, 429, 0)
	_, err := call("message.post", map[string]any{"channel": discordsim.General, "key": "k1", "text": "hi"})
	if e := connectors.AsError(err); e == nil || e.Code != connectors.CodeRateLimited || e.RetryAfterMs != 1500 {
		t.Fatalf("a 429: %+v", e)
	}
	sim.Limit(route, 1)
	if _, err := call("message.post", map[string]any{"channel": discordsim.General, "key": "k2", "text": "hi"}); err != nil {
		t.Fatal(err)
	}
	before := len(sim.Messages(discordsim.General))
	_, err = call("message.post", map[string]any{"channel": discordsim.General, "key": "k3", "text": "hi"})
	if e := connectors.AsError(err); e == nil || e.Code != connectors.CodeRateLimited || e.RetryAfterMs < 4000 {
		t.Fatalf("an exhausted bucket: %+v", e)
	}
	if len(sim.Messages(discordsim.General)) != before {
		t.Fatal("a post was sent into an exhausted bucket")
	}
	dana := sim.Post(discordsim.Dana, discordsim.Random, "mine", "")
	if _, err := call("message.edit", map[string]any{"channel": discordsim.Random, "id": dana, "text": "x"}); code(err) != connectors.CodeInvalid {
		t.Fatalf("editing Dana's message: %v", err)
	}
	raw, _ := call("channels.list", map[string]any{})
	if !strings.Contains(string(raw), `"id":"`+discordsim.Secret+`","name":"secret","kind":"private"`) {
		t.Fatalf("channels: %s", raw)
	}
	raw, _ = call("messages.list", map[string]any{"channel": discordsim.Random})
	if !strings.Contains(string(raw), `"name":"Dana"`) {
		t.Fatalf("Dana's name: %s", raw)
	}
}

// watcher runs Watch, collecting events.
type watcher struct {
	mu     sync.Mutex
	events []adapter.Event
	cursor json.RawMessage
	done   chan error
	cancel context.CancelFunc
}

func watch(x *discord.Session, cursor json.RawMessage) *watcher {
	ctx, cancel := context.WithCancel(context.Background())
	w := &watcher{done: make(chan error, 1), cancel: cancel, cursor: cursor}
	go func() {
		w.done <- x.Watch(ctxFor(ctx, ""), cursor, func(e adapter.Event) error {
			w.mu.Lock()
			w.events = append(w.events, e)
			w.cursor = e.Cursor
			w.mu.Unlock()
			return nil
		})
	}()
	return w
}

func (w *watcher) stop() json.RawMessage {
	w.cancel()
	<-w.done
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.cursor
}

func (w *watcher) names() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	var out []string
	for _, e := range w.events {
		out = append(out, e.Name+":"+e.ID)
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
		time.Sleep(20 * time.Millisecond)
	}
}

// The Gateway gives every event the contract raises, threads named by
// their parent channel; a dropped connection resumes from the cursor
// with nothing lost or doubled; a session Discord drops identifies again;
// a watch stopped and started again from its cursor resumes too.
func TestGateway(t *testing.T) {
	sim, srv := guild(t, discordsim.Options{Heartbeat: 100 * time.Millisecond})
	x := session(t, srv, discord.Options{Gateway: strings.Replace(srv.URL, "http", "ws", 1) + "/gateway"}, token)
	w := watch(x, nil)
	until(t, "the connection", func() bool { return sim.Open() == 1 })
	time.Sleep(100 * time.Millisecond) // READY

	first := sim.Post(discordsim.Dana, discordsim.General, "Hi <@"+discordsim.Lee+">", "")
	reply := sim.Post(discordsim.Lee, discordsim.General, "Hello", first)
	until(t, "the post and the reply", func() bool { return len(w.names()) == 2 })
	var p struct {
		Channel string
		Message messaging.Message
	}
	w.mu.Lock()
	_ = json.Unmarshal(w.events[1].Payload, &p)
	var p0 struct{ Message messaging.Message }
	_ = json.Unmarshal(w.events[0].Payload, &p0)
	w.mu.Unlock()
	if p.Channel != discordsim.General || p.Message.Thread != first || p.Message.ID != reply {
		t.Fatalf("the reply: %+v", p)
	}
	if p0.Message.Text != "Hi @"+discordsim.Lee || len(p0.Message.Mentions) != 1 {
		t.Fatalf("the post: %+v", p0.Message)
	}

	// Dropped: events while it is down come on the resumed session
	sim.Drop()
	sim.Edit(discordsim.General, first, "Hi again")
	sim.React(discordsim.Lee, discordsim.General, first, "👍", true)
	until(t, "the edit and reaction after the drop", func() bool { return len(w.names()) == 4 })
	_, idents, resumes := sim.Stats()
	if idents != 1 || resumes != 1 {
		t.Fatalf("identified %d times, resumed %d", idents, resumes)
	}
	w.mu.Lock()
	var r struct {
		Emoji string
		Added bool
	}
	_ = json.Unmarshal(w.events[3].Payload, &r)
	w.mu.Unlock()
	if r.Emoji != "thumbsup" || !r.Added {
		t.Fatalf("the reaction: %+v", r)
	}

	// Stopped and started from the cursor: what happened between comes once
	cur := w.stop()
	sim.Delete(first, reply) // the reply sits in the thread's channel
	w2 := watch(x, cur)
	until(t, "the delete after a restart", func() bool { return len(w2.names()) == 1 })
	if n := w2.names()[0]; n != "messageDeleted:d-"+reply {
		t.Fatalf("after the restart: %v", w2.names())
	}

	// A session Discord will not resume identifies again
	sim.Invalidate()
	sim.Drop()
	until(t, "a fresh session", func() bool { _, idents, _ := sim.Stats(); return idents == 2 })
	until(t, "the connection again", func() bool { return sim.Open() == 1 })
	time.Sleep(100 * time.Millisecond)
	sim.Post(discordsim.Dana, discordsim.General, "Still here", "")
	until(t, "a post on the new session", func() bool { return len(w2.names()) == 2 })
	w2.stop()
	if max, _, _ := sim.Stats(); max != 1 {
		t.Fatalf("%d connections were open at once", max)
	}
	all := append(w.names(), w2.names()...)
	seen := map[string]bool{}
	for _, n := range all {
		if seen[n] {
			t.Fatalf("an event came twice: %v", all)
		}
		if strings.ContainsAny(n[strings.Index(n, ":")+1:], ".:* >") { // job ids made from it are subject tokens
			t.Fatalf("an event id is not one subject token: %s", n)
		}
		seen[n] = true
	}
}

func TestText(t *testing.T) {
	if got := discord.ToDiscord("ping @1100000000000000011 now"); got != "ping <@1100000000000000011> now" {
		t.Fatal(got)
	}
	if got := discord.FromDiscord("ping <@!1100000000000000011>"); got != "ping @1100000000000000011" {
		t.Fatal(got)
	}
	if discord.EmojiOf("thumbsup") != "👍" || discord.NameOf("👍") != "thumbsup" || discord.EmojiOf("party:123") != "party:123" {
		t.Fatal("emoji names")
	}
	if n := discord.Nonce(strings.Repeat("k", 40)); len(n) > 25 || n == discord.Nonce(strings.Repeat("k", 41)) {
		t.Fatalf("a long key's nonce: %q", n)
	}
}

// The bot's parts (forge 26j-3d): the invite link with the bot's
// permissions (a golden file), joining a channel its role may view but
// not #staff, a keyed direct message to Lee, buttons as an action row
// read back, a press over the Gateway acknowledged and raised as
// actionChosen with the interaction's id, and a mention of the bot
// flagged in the list and on its event.
func TestBot(t *testing.T) {
	sim, srv := guild(t, discordsim.Options{Heartbeat: 100 * time.Millisecond})
	x := session(t, srv, discord.Options{Gateway: strings.Replace(srv.URL, "http", "ws", 1) + "/gateway"}, token)
	call := caller(x)
	in, plan := contracttest.RunBot(t, call, contracttest.BotOptions{Public: discordsim.Random, Private: discordsim.Staff, Member: discordsim.Lee, Install: messaging.InstallLink})
	contracttest.Golden(t, "invite.txt", []byte(in.URL+"\n"))
	if !strings.Contains(in.URL, "client_id="+discordsim.Bot) || !strings.Contains(in.URL, "guild_id="+discordsim.Guild) {
		t.Fatalf("the invite: %s", in.URL)
	}
	if _, err := call("dm.send", map[string]any{"member": "1199999999999999999", "key": "dm-x", "text": "hi"}); code(err) != connectors.CodeNotFound {
		t.Fatalf("a direct message to nobody: %v", err)
	}

	w := watch(x, nil)
	until(t, "the connection", func() bool { return sim.Open() == 1 })
	time.Sleep(100 * time.Millisecond) // READY
	iid := sim.Press(discordsim.Dana, discordsim.Random, plan.ID, "confirm")
	sim.Post(discordsim.Dana, discordsim.General, "<@"+discordsim.Bot+"> summarize", "")
	until(t, "the press and the mention", func() bool { return len(w.names()) >= 2 })
	w.stop()
	var press, mention map[string]any
	w.mu.Lock()
	for _, e := range w.events {
		var p map[string]any
		_ = json.Unmarshal(e.Payload, &p)
		switch {
		case e.Name == "actionChosen":
			press = p
		case e.Name == "messagePosted" && strings.Contains(string(e.Payload), "summarize"):
			mention = p
		}
	}
	w.mu.Unlock()
	if press == nil || press["id"] != "i-"+iid || press["action"] != "confirm" || press["user"] != discordsim.Dana || press["message"] != plan.ID || press["channel"] != discordsim.Random {
		t.Fatalf("the press: %v", press)
	}
	if sim.Acks[iid] != 1 {
		t.Fatalf("the press was answered %d times", sim.Acks[iid])
	}
	if mention == nil || mention["message"].(map[string]any)["botMentioned"] != true {
		t.Fatalf("the mention's event: %v", mention)
	}
	raw, err := call("messages.list", map[string]any{"channel": discordsim.General})
	if err != nil {
		t.Fatal(err)
	}
	var l struct{ Messages []messaging.Message }
	_ = json.Unmarshal(raw, &l)
	if len(l.Messages) != 1 || !l.Messages[0].BotMentioned {
		t.Fatalf("botMentioned in the list: %+v", l.Messages)
	}
}
