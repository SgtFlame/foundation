package slack_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/connectors/hooks/verify"
	"github.com/SgtFlame/foundation/backend/features/logging"
	"github.com/SgtFlame/foundation/backend/features/messaging"
	"github.com/SgtFlame/foundation/backend/features/messaging/contracttest"
	"github.com/SgtFlame/foundation/backend/features/messaging/slack"
	"github.com/SgtFlame/foundation/backend/features/messaging/slack/slacksim"
)

const token = "xoxb-test"

// clock is a settable clock.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time      { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) Add(d time.Duration) { c.mu.Lock(); c.t = c.t.Add(d); c.mu.Unlock() }

func ctxFor(op string) adapter.Context {
	return adapter.Context{Context: context.Background(), Contract: messaging.ContractRef, Operation: op, Connection: "c1", Log: logging.In("slack-test"),
		Args: features.ServiceArgs{Ctx: context.Background(), Principal: features.Principal{TenantID: 1}}}
}

func conn(tok, secret string) adapter.Connection {
	raw, _ := json.Marshal(map[string]string{"accessToken": tok, "signingSecret": secret, "hookUrl": "https://axiom.example.com/hooks/cx/h-slack"})
	return adapter.Connection{ID: "c1", Type: slack.TypeID, Tenant: 1, Settings: raw}
}

func workspace(t *testing.T, c *clock) (*slacksim.Server, *httptest.Server) {
	t.Helper()
	sim := slacksim.New(slacksim.Options{Token: token, SigningSecret: "sign", Now: c.Now})
	srv := httptest.NewServer(sim)
	t.Cleanup(srv.Close)
	sim.SetBase(srv.URL)
	return sim, srv
}

func caller(t *testing.T, srv *httptest.Server, c *clock, tok string) contracttest.Caller {
	t.Helper()
	sess, err := slack.Impl(slack.Options{Base: srv.URL + "/api", Now: c.Now}).Open(ctxFor(""), conn(tok, "sign"))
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

// chat.slack passes the chat.messaging suite against the pretend
// workspace: keyed posts, threads, changes since a cursor (the digest
// cursor, expiring after a week), reactions, files by the upload v2 flow
// and idempotent deletes.
func TestContractSuite(t *testing.T) {
	c := &clock{t: time.Unix(1_790_000_000, 0)}
	sim, srv := workspace(t, c)
	sim.Post(slacksim.Dana, slacksim.General, "Morning all", "")
	contracttest.Run(t, caller(t, srv, c, token), contracttest.Options{Self: slacksim.Bot, Expire: func() error {
		c.Add(slack.CursorAge + time.Hour)
		return nil
	}})
}

func TestTypeAndContractPassTheChecks(t *testing.T) {
	if ps := connectors.CheckType(slack.Type(), func(ref string) (connectors.Contract, bool) {
		if ref == messaging.ContractRef {
			return messaging.Contract(), true
		}
		return connectors.Contract{}, false
	}); len(ps) > 0 {
		t.Fatal(ps)
	}
}

// What other people do at Slack shows in the list: names, mentions and
// links as Markdown, threads, a deleted thread start with replies
// reported deleted.
func TestListing(t *testing.T) {
	c := &clock{t: time.Unix(1_790_000_000, 0)}
	sim, srv := workspace(t, c)
	call := caller(t, srv, c, token)
	first := sim.Post(slacksim.Dana, slacksim.General, "Ask <@U0LEE> about <https://example.test/plan|the plan> &amp; more", "")
	sim.Post(slacksim.Lee, slacksim.General, "On it", first)
	raw, err := call("messages.list", map[string]any{"channel": slacksim.General})
	if err != nil {
		t.Fatal(err)
	}
	var l struct {
		Messages []messaging.Message
		Cursor   string
	}
	_ = json.Unmarshal(raw, &l)
	if len(l.Messages) != 1 {
		t.Fatalf("the channel lists %+v", l.Messages)
	}
	m := l.Messages[0]
	if m.Text != "Ask @U0LEE about [the plan](https://example.test/plan) & more" || m.Author.Name != "Dana" || len(m.Mentions) != 1 || m.Mentions[0] != slacksim.Lee || m.Replies != 1 {
		t.Fatalf("Dana's message: %+v", m)
	}
	sim.Delete(slacksim.General, first)
	raw, err = call("messages.list", map[string]any{"channel": slacksim.General, "since": l.Cursor})
	if err != nil {
		t.Fatal(err)
	}
	var ch struct {
		Messages []messaging.Message
		Deleted  []string
	}
	_ = json.Unmarshal(raw, &ch)
	if len(ch.Deleted) != 1 || ch.Deleted[0] != first || len(ch.Messages) != 0 {
		t.Fatalf("the deleted thread start: %+v", ch)
	}
}

// Slack's refusals map to connector errors: a bad token is auth, a 429 is
// rateLimited with its Retry-After, a channel the app is not in invalid
// naming the fix, an outage unavailable.
func TestErrors(t *testing.T) {
	c := &clock{t: time.Unix(1_790_000_000, 0)}
	sim, srv := workspace(t, c)
	if _, err := caller(t, srv, c, "xoxb-wrong")("check", map[string]any{}); code(err) != connectors.CodeAuth {
		t.Fatalf("a bad token: %v", err)
	}
	call := caller(t, srv, c, token)
	sim.Fail("chat.postMessage", 1, "ratelimited", 12)
	_, err := call("message.post", map[string]any{"channel": slacksim.General, "key": "k1", "text": "hi"})
	if e := connectors.AsError(err); e == nil || e.Code != connectors.CodeRateLimited || e.RetryAfterMs != 12_000 {
		t.Fatalf("a 429: %+v", e)
	}
	sim.Fail("chat.postMessage", 1, "not_in_channel", 0)
	if _, err := call("message.post", map[string]any{"channel": slacksim.General, "key": "k1", "text": "hi"}); code(err) != connectors.CodeInvalid || !strings.Contains(err.Error(), "invite") {
		t.Fatalf("not in the channel: %v", err)
	}
	sim.Fail("conversations.list", 1, "internal_error", 0)
	if _, err := call("channels.list", map[string]any{}); code(err) != connectors.CodeUnavailable {
		t.Fatalf("an outage: %v", err)
	}
	if _, err := call("message.edit", map[string]any{"channel": slacksim.General, "id": sim.Post(slacksim.Dana, slacksim.General, "mine", ""), "text": "x"}); code(err) != connectors.CodeInvalid {
		t.Fatalf("editing Dana's message: %v", err)
	}
}

var simBase string

func receive(t *testing.T, secret string, body []byte, at time.Time, h http.Header) ([]adapter.Event, error) {
	t.Helper()
	if simBase == "" {
		_, srv := workspace(t, &clock{t: at})
		simBase = srv.URL + "/api"
		t.Cleanup(func() { simBase = "" })
	}
	if h == nil {
		h = verify.Sign(verify.Slack, "sign", body, at)
	}
	return slack.Impl(slack.Options{Base: simBase}).Receive.Receive(ctxFor(""), conn(token, secret), adapter.Callback{Method: http.MethodPost, Header: h, Body: body, ReceivedAt: at})
}

// The Events API's callbacks, signed as Slack signs them, become
// chat.messaging events with the event id as their id; an unsigned or
// stale one is refused; url_verification is answered with its challenge.
func TestReceive(t *testing.T) {
	at := time.Unix(1_790_000_000, 0)
	cases := []struct {
		event map[string]any
		name  string
		check func(p map[string]any) bool
	}{
		{map[string]any{"type": "message", "channel": "C1", "user": "U0DANA", "text": "hi <@U0BOT>", "ts": "1790000000.000100",
			"metadata": map[string]any{"event_type": "axiom_post", "event_payload": map[string]any{"key": "nx-1"}}}, "messagePosted",
			func(p map[string]any) bool {
				m := p["message"].(map[string]any)
				return m["id"] == "1790000000.000100" && m["text"] == "hi @U0BOT" && m["key"] == "nx-1" && m["author"].(map[string]any)["id"] == "U0DANA" && m["author"].(map[string]any)["name"] == "Dana"
			}},
		{map[string]any{"type": "message", "channel": "C1", "user": "U0LEE", "text": "re", "ts": "1790000000.000200", "thread_ts": "1790000000.000100"}, "messagePosted",
			func(p map[string]any) bool { return p["message"].(map[string]any)["thread"] == "1790000000.000100" }},
		{map[string]any{"type": "message", "subtype": "message_changed", "channel": "C1",
			"message":          map[string]any{"type": "message", "user": "U0DANA", "text": "hello", "ts": "1790000000.000100", "edited": map[string]any{"user": "U0DANA", "ts": "1790000001.000000"}},
			"previous_message": map[string]any{"type": "message", "user": "U0DANA", "text": "hi", "ts": "1790000000.000100"}}, "messageEdited",
			func(p map[string]any) bool {
				m := p["message"].(map[string]any)
				return m["text"] == "hello" && m["edited"] != nil
			}},
		{map[string]any{"type": "message", "subtype": "message_deleted", "channel": "C1", "deleted_ts": "1790000000.000100"}, "messageDeleted",
			func(p map[string]any) bool { return p["message"] == "1790000000.000100" }},
		{map[string]any{"type": "reaction_added", "user": "U0LEE", "reaction": "thumbsup", "item": map[string]any{"type": "message", "channel": "C1", "ts": "1790000000.000100"}}, "reactionChanged",
			func(p map[string]any) bool {
				return p["channel"] == "C1" && p["emoji"] == "thumbsup" && p["added"] == true
			}},
		{map[string]any{"type": "member_joined_channel", "user": "U0LEE", "channel": "C1"}, "channelChanged",
			func(p map[string]any) bool { return p["channel"] == "C1" }},
		{map[string]any{"type": "channel_rename", "channel": map[string]any{"id": "C1", "name": "renamed"}}, "channelChanged",
			func(p map[string]any) bool { return p["channel"] == "C1" }},
	}
	for i, tc := range cases {
		body := slacksim.Envelope("Ev"+string(rune('A'+i)), tc.event, at)
		evs, err := receive(t, "sign", body, at, nil)
		if err != nil || len(evs) != 1 {
			t.Fatalf("%s: %v %v", tc.name, evs, err)
		}
		var p map[string]any
		_ = json.Unmarshal(evs[0].Payload, &p)
		if evs[0].Name != tc.name || evs[0].ID != "Ev"+string(rune('A'+i)) || p["id"] != evs[0].ID || !tc.check(p) {
			t.Fatalf("%s: %s %s", tc.name, evs[0].Name, evs[0].Payload)
		}
	}
	body := slacksim.Envelope("EvX", map[string]any{"type": "message", "channel": "C1", "text": "x", "ts": "1"}, at)
	if _, err := receive(t, "other", body, at, nil); code(err) != connectors.CodeInvalid {
		t.Fatalf("another secret: %v", err)
	}
	if _, err := receive(t, "sign", body, at.Add(10*time.Minute), verify.Sign(verify.Slack, "sign", body, at)); code(err) != connectors.CodeInvalid {
		t.Fatalf("a stale signature: %v", err)
	}
	if evs, err := receive(t, "sign", slacksim.Envelope("EvY", map[string]any{"type": "app_mention", "channel": "C1"}, at), at, nil); err != nil || len(evs) != 0 {
		t.Fatalf("an event the contract has no name for: %v %v", evs, err)
	}
	ans, ok := slack.Impl(slack.Options{}).Challenge.Challenge(adapter.Callback{Body: []byte(`{"type":"url_verification","token":"t","challenge":"3eZbrw1aBm2rZgRNFdxV2595E9CY3gmdALWMmHkvFXO7tYXAYM8P"}`)})
	if !ok || ans.Body != "3eZbrw1aBm2rZgRNFdxV2595E9CY3gmdALWMmHkvFXO7tYXAYM8P" || ans.ContentType != "text/plain" {
		t.Fatalf("url_verification: %+v %v", ans, ok)
	}
	if _, ok := slack.Impl(slack.Options{}).Challenge.Challenge(adapter.Callback{Body: body}); ok {
		t.Fatal("an event was taken as a challenge")
	}
}

// Text goes both ways: Markdown mentions and links become Slack's, with
// Slack's escapes, and come back unchanged.
func TestText(t *testing.T) {
	md := "Ping @U0DANA: see [notes](https://example.test/n?a=1&b=2) <soon> & thanks"
	sl := slack.ToSlack(md)
	if sl != "Ping <@U0DANA>: see <https://example.test/n?a=1&amp;b=2|notes> &lt;soon&gt; &amp; thanks" {
		t.Fatalf("to Slack: %s", sl)
	}
	if back := slack.FromSlack(sl); back != md {
		t.Fatalf("back: %s", back)
	}
	if got := slack.FromSlack("Shipped :tada: at 10:30:15"); got != "Shipped 🎉 at 10:30:15" {
		t.Fatal(got)
	}
	if got := slack.FromSlack("<!here> in <#C1|general>"); got != "@here in #general" {
		t.Fatal(got)
	}
}

// The bot's parts (forge 26j-3d): the manifest link (its manifest a
// golden file), joining #random but not #secret, a keyed direct message
// to Lee, Block Kit buttons read back, a press verified and raised as
// actionChosen once per press, and a mention of the bot flagged both in
// the list and on its event.
func TestBot(t *testing.T) {
	c := &clock{t: time.Unix(1_790_000_000, 0)}
	sim, srv := workspace(t, c)
	call := caller(t, srv, c, token)
	in, plan := contracttest.RunBot(t, call, contracttest.BotOptions{Public: slacksim.Random, Private: slacksim.Secret, Member: slacksim.Lee, Install: messaging.InstallLink})
	if !strings.HasPrefix(in.URL, slack.ManifestURL) || in.FileName == "" {
		t.Fatalf("the install: %+v", in)
	}
	contracttest.Golden(t, "manifest.json", slack.Manifest("https://axiom.example.com/hooks/cx/h-slack"))
	var blocks []map[string]any
	for _, m := range sim.Messages(slacksim.Random) {
		if m.TS == plan.ID {
			_ = json.Unmarshal(m.Blocks, &blocks)
		}
	}
	if len(blocks) != 2 || blocks[1]["block_id"] != slack.ActionsBlock {
		t.Fatalf("the plan's blocks: %v", blocks)
	}
	// Dana presses Confirm: verified, and the same press delivered twice is one event
	var v slacksim.Message
	for _, m := range sim.Messages(slacksim.Random) {
		if m.TS == plan.ID {
			v = m
		}
	}
	at := c.Now()
	body := slacksim.Interaction(slacksim.Dana, slacksim.Random, v, "confirm", at)
	var ids []string
	for i := 0; i < 2; i++ {
		evs, err := receive(t, "sign", body, at, nil)
		if err != nil || len(evs) != 1 || evs[0].Name != "actionChosen" {
			t.Fatalf("the press: %v %v", evs, err)
		}
		var p map[string]any
		_ = json.Unmarshal(evs[0].Payload, &p)
		if p["action"] != "confirm" || p["user"] != slacksim.Dana || p["message"] != plan.ID || p["channel"] != slacksim.Random || p["id"] != evs[0].ID || strings.ContainsAny(evs[0].ID, ". ") {
			t.Fatalf("the press: %s", evs[0].Payload)
		}
		ids = append(ids, evs[0].ID)
	}
	if ids[0] != ids[1] {
		t.Fatalf("a redelivered press has two ids: %v", ids)
	}
	if _, err := receive(t, "other", body, at, nil); code(err) != connectors.CodeInvalid {
		t.Fatalf("a press signed with another secret: %v", err)
	}
	// A mention of the bot is flagged; one of Lee is not
	sim.Post(slacksim.Dana, slacksim.General, "<@U0BOT> summarize", "")
	sim.Post(slacksim.Dana, slacksim.General, "<@U0LEE> hi", "")
	raw, err := call("messages.list", map[string]any{"channel": slacksim.General})
	if err != nil {
		t.Fatal(err)
	}
	var l struct{ Messages []messaging.Message }
	_ = json.Unmarshal(raw, &l)
	if len(l.Messages) != 2 || !l.Messages[0].BotMentioned || l.Messages[1].BotMentioned {
		t.Fatalf("botMentioned in the list: %+v", l.Messages)
	}
	evs, err := receive(t, "sign", slacksim.Envelope("EvM", map[string]any{"type": "message", "channel": slacksim.General, "user": slacksim.Dana, "text": "<@U0BOT> go", "ts": "1790000009.000100"}, at), at, nil)
	if err != nil || len(evs) != 1 || !strings.Contains(string(evs[0].Payload), `"botMentioned":true`) {
		t.Fatalf("botMentioned on the event: %v %v", evs, err)
	}
}
