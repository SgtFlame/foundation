package msgtest_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/messaging"
	"github.com/SgtFlame/foundation/backend/features/messaging/contracttest"
	"github.com/SgtFlame/foundation/backend/features/messaging/msgtest"
)

var update = flag.Bool("update", false, "rewrite the golden files")

func ctxFor(contract string) adapter.Context {
	return adapter.Context{Context: context.Background(), Contract: contract, Args: features.ServiceArgs{Ctx: context.Background(), Principal: features.Principal{TenantID: 1}}}
}

func open(t *testing.T, s *msgtest.Server, conn, settings string) adapter.Session {
	t.Helper()
	sess, err := s.Impl().Open(ctxFor(messaging.ContractRef), adapter.Connection{ID: conn, Type: msgtest.TypeID, Tenant: 1, Settings: json.RawMessage(settings)})
	if err != nil {
		t.Fatal(err)
	}
	return sess
}

func caller(sess adapter.Session, contract string) contracttest.Caller {
	return func(op string, args any) (json.RawMessage, error) {
		raw, _ := json.Marshal(args)
		c := ctxFor(contract)
		c.Operation = op
		return sess.Call(c, op, raw)
	}
}

func TestContractSuite(t *testing.T) {
	sess := open(t, msgtest.New(), "c1", `{"user":"u-tony","name":"Tony"}`)
	control := caller(sess, msgtest.ControlRef)
	contracttest.Run(t, caller(sess, messaging.ContractRef), contracttest.Options{Self: "u-tony", Expire: func() error {
		_, err := control("expireCursor", map[string]any{})
		return err
	}})
}

func TestStyledChannels(t *testing.T) {
	sess := open(t, msgtest.New(), "c1", `{"user":"u-tony","name":"Tony"}`)
	control := caller(sess, msgtest.ControlRef)
	var posts, forum struct{ ID string }
	for _, c := range []struct {
		args any
		into *struct{ ID string }
	}{
		{map[string]any{"name": "news", "style": "posts"}, &posts},
		{map[string]any{"name": "questions", "style": "forum", "tags": []string{"biology", "maths"}}, &forum},
	} {
		raw, err := control("addChannel", c.args)
		if err != nil {
			t.Fatal(err)
		}
		_ = json.Unmarshal(raw, c.into)
	}
	if _, err := control("addChannel", map[string]any{"name": "bad", "tags": []string{"x"}}); err == nil {
		t.Error("a chat channel took tags")
	}
	contracttest.RunStyles(t, caller(sess, messaging.ContractRef), contracttest.StyleOptions{Posts: posts.ID, Forum: forum.ID, Tag: "biology"})
	// Someone at the service starts a topic: its subject and kept tags come back.
	raw, err := control("post", map[string]any{"channel": forum.ID, "user": "u-dana", "text": "Help", "subject": "Fractions", "tags": []string{"maths", "art"}})
	if err != nil {
		t.Fatal(err)
	}
	var id struct{ ID string }
	_ = json.Unmarshal(raw, &id)
	raw, _ = caller(sess, messaging.ContractRef)("messages.list", map[string]any{"channel": forum.ID})
	var l struct{ Messages []messaging.Message }
	_ = json.Unmarshal(raw, &l)
	found := false
	for _, m := range l.Messages {
		if m.ID == id.ID {
			found = m.Subject == "Fractions" && len(m.Tags) == 1 && m.Tags[0] == "maths"
		}
	}
	if !found {
		t.Errorf("the outside topic is not listed with its subject and tag: %+v", l.Messages)
	}
	if _, err := control("post", map[string]any{"channel": forum.ID, "text": "No title"}); err == nil {
		t.Error("a forum topic without a subject was posted from outside")
	}
}

func TestContractsPassTheChecks(t *testing.T) {
	for _, c := range []connectors.Contract{messaging.Contract(), msgtest.ControlContract()} {
		if ps := connectors.CheckContract(c); len(ps) > 0 {
			t.Fatalf("%s: %v", c.Ref(), ps)
		}
	}
	if ps := connectors.CheckType(msgtest.Type(), func(ref string) (connectors.Contract, bool) {
		switch ref {
		case messaging.ContractRef:
			return messaging.Contract(), true
		case msgtest.ControlRef:
			return msgtest.ControlContract(), true
		}
		return connectors.Contract{}, false
	}); len(ps) > 0 {
		t.Fatal(ps)
	}
}

// Every chat.messaging operation maps to the same tool spec and vendor
// functions as its golden files (testdata/golden, -update to accept a
// deliberate change).
func TestToolShapes(t *testing.T) {
	c := messaging.Contract()
	for _, op := range c.Operations {
		spec, _ := json.Marshal(connectors.ToolSpec(c, op))
		golden(t, op.ID+".toolspec.json", spec)
		golden(t, op.ID+".mcp.json", connectors.MCPTool(c, op))
		for _, vendor := range []string{connectors.VendorGemini, connectors.VendorAnthropic, connectors.VendorOpenAI} {
			f, err := connectors.FunctionSpec(c, op, vendor)
			if err != nil {
				t.Fatal(err)
			}
			golden(t, op.ID+"."+vendor+".json", f)
		}
		if name := connectors.WireName(connectors.ToolName(c.ID, op.ID)); len(name) > connectors.MaxToolName || strings.Contains(name, ".") {
			t.Errorf("wire name %q", name)
		}
	}
}

func golden(t *testing.T, name string, got json.RawMessage) {
	t.Helper()
	var buf bytes.Buffer
	if err := json.Indent(&buf, got, "", "  "); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	buf.WriteByte('\n')
	path := filepath.Join("testdata", "golden", name)
	if *update {
		_ = os.MkdirAll(filepath.Dir(path), 0o755)
		if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%s: %v (run with -update)", name, err)
	}
	if !bytes.Equal(want, buf.Bytes()) {
		t.Errorf("%s differs from its golden file (run with -update to accept):\n%s", name, buf.String())
	}
}

func TestFaultsAndOwnMessages(t *testing.T) {
	s := msgtest.New()
	a := open(t, s, "a", `{"workspace":"acme","user":"u-anna","name":"Anna"}`)
	b := open(t, s, "b", `{"workspace":"acme","user":"u-ben","name":"Ben"}`)
	ma, ctl := caller(a, messaging.ContractRef), caller(a, msgtest.ControlRef)
	if _, err := ctl("fail", map[string]any{"operation": "message.post", "times": 1, "kind": "rateLimited"}); err != nil {
		t.Fatal(err)
	}
	post := map[string]any{"channel": "general", "key": "k1", "text": "hi @u-ben"}
	_, err := ma("message.post", post)
	var ce *connectors.Error
	if !errors.As(err, &ce) || ce.Code != connectors.CodeRateLimited || !ce.Retryable() {
		t.Fatalf("%v", err)
	}
	raw, err := ma("message.post", post)
	if err != nil {
		t.Fatal(err)
	}
	var m messaging.Message
	_ = json.Unmarshal(raw, &m)
	if len(m.Mentions) != 1 || m.Mentions[0] != "u-ben" || m.Key != "k1" {
		t.Fatalf("%s", raw)
	}
	// Ben's connection shares the workspace: he sees Anna's post, and may
	// neither edit nor delete it.
	mb := caller(b, messaging.ContractRef)
	raw, _ = mb("messages.list", map[string]any{"channel": "general"})
	if !strings.Contains(string(raw), m.ID) {
		t.Fatalf("ben does not see anna's post: %s", raw)
	}
	for _, op := range []string{"message.edit", "message.delete"} {
		if _, err := mb(op, map[string]any{"channel": "general", "id": m.ID, "text": "x"}); !errors.As(err, &ce) || ce.Code != connectors.CodeInvalid {
			t.Errorf("%s of someone else's message: %v", op, err)
		}
	}
	// A private channel is seen only by its members.
	if _, err := ctl("addChannel", map[string]any{"name": "secret", "kind": "private", "members": []string{"u-anna"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := mb("messages.list", map[string]any{"channel": "c-secret"}); !errors.As(err, &ce) || ce.Code != connectors.CodeNotFound {
		t.Errorf("ben listed a private channel he is not in: %v", err)
	}
	if _, err := ma("messages.list", map[string]any{"channel": "c-secret"}); err != nil {
		t.Errorf("anna cannot list her private channel: %v", err)
	}
}

// Two connections in one workspace each get every change as a notice (a
// connection's own posts too, with their key); a dropped notice is still
// in the next list.
func TestWatchBothWays(t *testing.T) {
	s := msgtest.New()
	a := open(t, s, "a", `{"workspace":"acme","user":"u-anna"}`)
	b := open(t, s, "b", `{"workspace":"acme","user":"u-ben"}`)
	wctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var mu sync.Mutex
	seen := map[string][]string{}
	var wg sync.WaitGroup
	for name, sess := range map[string]adapter.Session{"a": a, "b": b} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c := ctxFor(messaging.ContractRef)
			c.Context = wctx
			_ = sess.(adapter.Watcher).Watch(c, nil, func(e adapter.Event) error {
				var p struct {
					ID      string          `json:"id"`
					Message json.RawMessage `json:"message"`
				}
				_ = json.Unmarshal(e.Payload, &p)
				if !strings.HasPrefix(p.ID, name+"-") || e.ID != p.ID {
					t.Errorf("notice id %q (event %q) on connection %s", p.ID, e.ID, name)
				}
				mu.Lock()
				seen[name] = append(seen[name], e.Name)
				mu.Unlock()
				return nil
			})
		}()
	}
	ma, ctl := caller(a, messaging.ContractRef), caller(a, msgtest.ControlRef)
	raw, err := ma("message.post", map[string]any{"channel": "general", "key": "nx-1", "text": "from the bridge"})
	if err != nil {
		t.Fatal(err)
	}
	var mine messaging.Message
	_ = json.Unmarshal(raw, &mine)
	if _, err := ctl("dropNotifications", map[string]any{"n": 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := ctl("post", map[string]any{"user": "u-dana", "text": "lost notice"}); err != nil {
		t.Fatal(err)
	}
	if _, err := ctl("react", map[string]any{"id": mine.ID, "emoji": "tada"}); err != nil {
		t.Fatal(err)
	}
	if _, err := ctl("edit", map[string]any{"id": mine.ID, "text": "edited outside"}); err != nil {
		t.Fatal(err)
	}
	if _, err := ctl("delete", map[string]any{"id": mine.ID}); err != nil {
		t.Fatal(err)
	}
	want := []string{"messagePosted", "reactionChanged", "messageEdited", "messageDeleted"}
	deadline := time.Now().Add(2 * time.Second)
	for {
		mu.Lock()
		done := len(seen["a"]) >= len(want) && len(seen["b"]) >= len(want)
		mu.Unlock()
		if done || time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	wg.Wait()
	for _, name := range []string{"a", "b"} {
		if strings.Join(seen[name], ",") != strings.Join(want, ",") {
			t.Errorf("connection %s saw %v, want %v", name, seen[name], want)
		}
	}
	// The lost notice's message is still listed.
	raw, _ = caller(b, messaging.ContractRef)("messages.list", map[string]any{"channel": "general", "since": "0"})
	if !strings.Contains(string(raw), "lost notice") || !strings.Contains(string(raw), mine.ID) {
		t.Fatalf("%s", raw)
	}
}

// The bot's parts (forge 26j-3a): the install link, joining a public
// channel and not a private one, a keyed direct message, buttons on a post,
// botMentioned as each connection sees a message, and a press raising
// actionChosen with who pressed.
func TestBot(t *testing.T) {
	s := msgtest.New()
	bot := open(t, s, "bot", `{"workspace":"acme","user":"u-axiom","name":"Axiom"}`)
	m, ctl := caller(bot, messaging.ContractRef), caller(bot, msgtest.ControlRef)
	var ce *connectors.Error
	raw, err := m("bot.install", map[string]any{})
	var in messaging.Install
	_ = json.Unmarshal(raw, &in)
	if err != nil || in.Kind != messaging.InstallLink || in.URL == "" || in.Instructions == "" {
		t.Fatalf("%s %v", raw, err)
	}
	if _, err := ctl("addChannel", map[string]any{"name": "open", "members": []string{"u-dana"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := ctl("addChannel", map[string]any{"name": "closed", "kind": "private", "members": []string{"u-dana"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := m("channel.join", map[string]any{"channel": "c-open"}); err != nil {
		t.Fatal(err)
	}
	if _, err := m("channel.join", map[string]any{"channel": "c-closed"}); !errors.As(err, &ce) || ce.Code != connectors.CodeInvalid {
		t.Fatalf("joined a private channel: %v", err)
	}
	// a keyed direct message, sent once
	dm := map[string]any{"member": "u-dana", "key": "link-1", "text": "Open https://example.com/link/abc"}
	raw1, err := m("dm.send", dm)
	raw2, _ := m("dm.send", dm)
	var d1, d2 messaging.Message
	_ = json.Unmarshal(raw1, &d1)
	_ = json.Unmarshal(raw2, &d2)
	if err != nil || d1.ID == "" || d1.ID != d2.ID || !strings.HasPrefix(d1.Channel, "d-") {
		t.Fatalf("%s %s %v", raw1, raw2, err)
	}
	// a mention of the bot is flagged for the bot, not for Dana
	dana := open(t, s, "dana", `{"workspace":"acme","user":"u-dana"}`)
	id, _ := ctl("post", map[string]any{"channel": "c-open", "user": "u-lee", "text": "@u-axiom catch me up"})
	var posted struct{ ID string }
	_ = json.Unmarshal(id, &posted)
	for name, sess := range map[string]adapter.Session{"bot": bot, "dana": dana} {
		raw, _ := caller(sess, messaging.ContractRef)("messages.list", map[string]any{"channel": "c-open"})
		var page struct{ Messages []messaging.Message }
		_ = json.Unmarshal(raw, &page)
		if len(page.Messages) != 1 || page.Messages[0].BotMentioned != (name == "bot") {
			t.Errorf("%s sees %s", name, raw)
		}
	}
	// buttons on a reply, pressed by Lee
	raw, err = m("message.post", map[string]any{"channel": "c-open", "key": "plan-1", "thread": posted.ID, "text": "The plan", "actions": []any{map[string]any{"id": "confirm", "label": "Confirm", "style": "primary"}, map[string]any{"id": "change", "label": "Change…"}}})
	var plan messaging.Message
	_ = json.Unmarshal(raw, &plan)
	if err != nil || len(plan.Actions) != 2 {
		t.Fatalf("%s %v", raw, err)
	}
	if _, err := ctl("press", map[string]any{"channel": "c-open", "id": plan.ID, "action": "nope"}); !errors.As(err, &ce) || ce.Code != connectors.CodeNotFound {
		t.Fatalf("pressed a button the message has not: %v", err)
	}
	if _, err := ctl("press", map[string]any{"channel": "c-open", "id": plan.ID, "action": "confirm", "user": "u-lee"}); err != nil {
		t.Fatal(err)
	}
	wctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := ctxFor(messaging.ContractRef)
	c.Context = wctx
	done := errors.New("done")
	var got map[string]any
	_ = bot.(adapter.Watcher).Watch(c, nil, func(e adapter.Event) error {
		if e.Name == "actionChosen" {
			_ = json.Unmarshal(e.Payload, &got)
			return done
		}
		return nil
	})
	if got["action"] != "confirm" || got["user"] != "u-lee" || got["message"] != plan.ID || got["thread"] != posted.ID {
		t.Fatalf("%v", got)
	}
}
