package ses_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/mailbulk"
	"github.com/SgtFlame/foundation/backend/features/mailbulk/contracttest"
	"github.com/SgtFlame/foundation/backend/features/mailbulk/ses"
	"github.com/SgtFlame/foundation/backend/features/mailbulk/ses/sessim"
)

func ctx() adapter.Context {
	return adapter.Context{Context: context.Background(), Contract: mailbulk.ContractRef, Args: features.ServiceArgs{Ctx: context.Background(), Principal: features.Principal{TenantID: 1}}}
}

func conn(settings string) adapter.Connection {
	return adapter.Connection{ID: "c1", Type: ses.TypeID, Tenant: 1, Settings: json.RawMessage(settings)}
}

func open(t *testing.T, sim *sessim.Simulator, settings string) contracttest.Caller {
	t.Helper()
	sess, err := ses.Impl(sim.Options()).Open(ctx(), conn(settings))
	if err != nil {
		t.Fatal(err)
	}
	return func(op string, args any) (json.RawMessage, error) {
		raw, _ := json.Marshal(args)
		c := ctx()
		c.Operation = op
		return sess.Call(c, op, raw)
	}
}

func receive(sim *sessim.Simulator, settings string, n sessim.Notification) ([]adapter.Event, error) {
	return ses.Impl(sim.Options()).Receive.Receive(ctx(), conn(settings), adapter.Callback{Method: "POST", Header: n.Header, Body: n.Body, ReceivedAt: time.Now()})
}

func names(t *testing.T, sim *sessim.Simulator, messageID string) []string {
	t.Helper()
	var out []string
	for _, n := range sim.Notifications(messageID) {
		evs, err := receive(sim, sim.Settings(), n)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range evs {
			out = append(out, e.Name)
		}
	}
	return out
}

func TestContractSuite(t *testing.T) {
	sim := sessim.New()
	defer sim.Close()
	contracttest.Run(t, open(t, sim, sim.Settings()), contracttest.Options{
		Domain: "ledgerly.test", Unverified: "elsewhere.test", To: "success@simulator.amazonses.com", Bounce: "bounce@simulator.amazonses.com",
		Verify: func(d string) error { sim.Verify(d); return nil },
		Events: func(id string) ([]string, error) { return names(t, sim, id), nil },
	})
}

type results struct{ Results []mailbulk.Result }

func send(t *testing.T, call contracttest.Caller, key string, to ...string) (results, error) {
	t.Helper()
	var rs []map[string]any
	for i, a := range to {
		rs = append(rs, map[string]any{"key": key + "-" + string(rune('a'+i)), "to": a, "name": "Dana", "merge": map[string]string{"plan": "Team"},
			"headers": map[string]string{"List-Unsubscribe": "<https://ledgerly.test/u/1>", "List-Unsubscribe-Post": "List-Unsubscribe=One-Click"}})
	}
	raw, err := call("send", map[string]any{"key": key, "from": "news@ledgerly.test", "fromName": "Ledgerly", "replyTo": "hello@ledgerly.test",
		"subject": "Hi {{name}}", "text": "Your plan: {{plan}}", "html": "<p>{{name}} & {{plan}}</p>", "tags": []string{"spring sale"}, "recipients": rs})
	var out results
	_ = json.Unmarshal(raw, &out)
	return out, err
}

// Each recipient is its own SES message, merged, with its headers, the
// configuration set, the reply-to and tags SES accepts.
func TestSendShape(t *testing.T) {
	sim := sessim.New()
	defer sim.Close()
	sim.Verify("ledgerly.test")
	call := open(t, sim, sim.Settings())
	r, err := send(t, call, "s1", "dana@example.com", "lee@example.com")
	if err != nil || len(r.Results) != 2 {
		t.Fatal(r, err)
	}
	ms := sim.Messages()
	if len(ms) != 2 {
		t.Fatal(ms)
	}
	m := ms[0]
	if m.ID != r.Results[0].MessageID || m.To != "dana@example.com" || m.Subject != "Hi Dana" || m.Text != "Your plan: Team" || m.HTML != "<p>Dana & Team</p>" ||
		m.ConfigurationSet != "axiom" || len(m.ReplyTo) != 1 || m.Headers["List-Unsubscribe-Post"] != "List-Unsubscribe=One-Click" ||
		m.Tags["axiomKey"] != "s1-a" || m.Tags["axiomTag1"] != "spring_sale" || m.From != "news@ledgerly.test" {
		t.Fatalf("%+v", m)
	}
}

// A throttle part way defers the rest; on the first recipient it is the
// call's error, so the job retries.
func TestThrottleDefers(t *testing.T) {
	sim := sessim.New()
	defer sim.Close()
	sim.Verify("ledgerly.test")
	call := open(t, sim, sim.Settings())
	sim.Throttle(1, 5)
	r, err := send(t, call, "t1", "a@example.com", "b@example.com", "c@example.com")
	if err != nil || r.Results[0].Status != mailbulk.Accepted || r.Results[1].Status != mailbulk.Deferred || r.Results[2].Status != mailbulk.Deferred {
		t.Fatal(r, err)
	}
	if _, err := send(t, call, "t2", "d@example.com"); contracttest.Code(err) != connectors.CodeRateLimited {
		t.Fatal(err)
	}
	sim.Throttle(0, 0)
	// the deferred go again under a new batch key; the one sent is a duplicate
	r, err = send(t, call, "t1x", "a@example.com", "b@example.com")
	if err != nil {
		t.Fatal(err)
	}
	r2, _ := send(t, call, "t1", "a@example.com")
	if r2.Results[0].Status != mailbulk.Accepted || len(r2.Results) != 3 {
		t.Fatalf("a batch key sent before gives its first results: %+v", r2)
	}
	if len(sim.Messages()) != 3 {
		t.Fatalf("%d messages", len(sim.Messages()))
	}
}

// A domain waiting for its DKIM records gives them and is not sendable;
// an unknown one has none; wrong credentials are auth, not retried.
func TestIdentities(t *testing.T) {
	sim := sessim.New()
	defer sim.Close()
	sim.Add("pending.test")
	call := open(t, sim, sim.Settings())
	var id mailbulk.Identity
	raw, err := call("identity.status", map[string]any{"domain": "pending.test"})
	_ = json.Unmarshal(raw, &id)
	if err != nil || id.Verified || id.DKIM != "pending" || len(id.Records) != 3 || !strings.HasSuffix(id.Records[0].Value, ".dkim.amazonses.com") || id.Records[0].Name != "tok1p._domainkey.pending.test" {
		t.Fatal(id, err)
	}
	raw, err = call("identity.status", map[string]any{"domain": "unknown.test"})
	_ = json.Unmarshal(raw, &id)
	if err != nil || id.Verified || id.DKIM != "none" || len(id.Records) != 0 {
		t.Fatal(id, err)
	}
	bad := strings.Replace(sim.Settings(), sim.Secret, "wrong", 1)
	_, err = open(t, sim, bad)("check", map[string]any{})
	var ce *connectors.Error
	if contracttest.Code(err) != connectors.CodeAuth || !asError(err, &ce) || ce.Retryable() {
		t.Fatal(err)
	}
}

func asError(err error, ce **connectors.Error) bool {
	e, ok := err.(*connectors.Error)
	*ce = e
	return ok
}

// SNS deliveries: the subscription is confirmed by its link; opens and
// clicks become events with their link; a repeated delivery keeps its
// ids; a forged signature, another topic or a certificate off SNS's
// hosts is refused.
func TestReceive(t *testing.T) {
	sim := sessim.New()
	defer sim.Close()
	sim.Verify("ledgerly.test")
	st := sim.Settings()
	if evs, err := receive(sim, st, sim.Subscribe()); err != nil || len(evs) != 0 || !sim.Confirmed() {
		t.Fatal(evs, err, sim.Confirmed())
	}
	r, _ := send(t, open(t, sim, st), "r1", "Dana@Example.com")
	id := r.Results[0].MessageID
	if err := sim.Open(id); err != nil {
		t.Fatal(err)
	}
	if err := sim.Click(id, "https://ledgerly.test/pricing"); err != nil {
		t.Fatal(err)
	}
	ns := sim.Notifications(id)
	if len(ns) != 3 {
		t.Fatal(len(ns))
	}
	var got []string
	for _, n := range ns {
		evs, err := receive(sim, st, n)
		if err != nil || len(evs) != 1 {
			t.Fatal(evs, err)
		}
		var p map[string]any
		_ = json.Unmarshal(evs[0].Payload, &p)
		if p["messageId"] != id || p["to"] != "dana@example.com" || !strings.HasPrefix(evs[0].ID, "c1-") || strings.ContainsAny(evs[0].ID, ".:") {
			t.Fatal(evs[0].ID, p)
		}
		if evs[0].Name == "clicked" && p["url"] != "https://ledgerly.test/pricing" {
			t.Fatal(p)
		}
		got = append(got, evs[0].Name)
		again, _ := receive(sim, st, n)
		if again[0].ID != evs[0].ID {
			t.Fatal("a repeated delivery changed its id")
		}
	}
	if strings.Join(got, ",") != "delivered,opened,clicked" {
		t.Fatal(got)
	}
	if _, err := receive(sim, st, sim.Forge(id)); contracttest.Code(err) != connectors.CodeInvalid {
		t.Fatalf("forged: %v", err)
	}
	other := strings.Replace(st, sim.TopicArn, "arn:aws:sns:us-east-1:999:other", 1)
	if _, err := receive(sim, other, ns[0]); contracttest.Code(err) != connectors.CodeInvalid {
		t.Fatalf("another topic: %v", err)
	}
	o := sim.Options()
	o.SNSHost = nil // only sns.<region>.amazonaws.com
	if _, err := ses.Impl(o).Receive.Receive(ctx(), conn(st), adapter.Callback{Body: sim.Subscribe().Body}); contracttest.Code(err) != connectors.CodeInvalid {
		t.Fatalf("certificate off SNS: %v", err)
	}
}

// A bounce and a complaint come back as mail.bulk's events.
func TestBounceAndComplaint(t *testing.T) {
	sim := sessim.New()
	defer sim.Close()
	sim.Verify("ledgerly.test")
	call := open(t, sim, sim.Settings())
	r, _ := send(t, call, "b1", "bounce+x@simulator.amazonses.com", "complaint@simulator.amazonses.com")
	var p map[string]any
	evs, _ := receive(sim, sim.Settings(), sim.Notifications(r.Results[0].MessageID)[0])
	_ = json.Unmarshal(evs[0].Payload, &p)
	if evs[0].Name != "bounced" || p["type"] != "permanent" || !strings.Contains(p["reason"].(string), "550") {
		t.Fatal(evs[0].Name, p)
	}
	if n := names(t, sim, r.Results[1].MessageID); strings.Join(n, ",") != "delivered,complained" {
		t.Fatal(n)
	}
}

func TestMetadata(t *testing.T) {
	if p := connectors.CheckType(ses.Type(), func(ref string) (connectors.Contract, bool) {
		return mailbulk.Contract(), ref == mailbulk.ContractRef
	}); len(p) > 0 {
		t.Fatal(p)
	}
}
