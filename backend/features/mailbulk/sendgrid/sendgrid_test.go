package sendgrid_test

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
	"github.com/SgtFlame/foundation/backend/features/mailbulk/sendgrid"
	"github.com/SgtFlame/foundation/backend/features/mailbulk/sendgrid/sgsim"
)

func ctx() adapter.Context {
	return adapter.Context{Context: context.Background(), Contract: mailbulk.ContractRef, Args: features.ServiceArgs{Ctx: context.Background(), Principal: features.Principal{TenantID: 1}}}
}

func conn(settings string) adapter.Connection {
	return adapter.Connection{ID: "c1", Type: sendgrid.TypeID, Tenant: 1, Settings: json.RawMessage(settings)}
}

func open(t *testing.T, sim *sgsim.Simulator, settings string) contracttest.Caller {
	t.Helper()
	sess, err := sendgrid.Impl(sim.Options()).Open(ctx(), conn(settings))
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

func receive(sim *sgsim.Simulator, settings string, p sgsim.Post) ([]adapter.Event, error) {
	return sendgrid.Impl(sim.Options()).Receive.Receive(ctx(), conn(settings), adapter.Callback{Method: "POST", Header: p.Header, Body: p.Body, ReceivedAt: time.Now()})
}

func names(t *testing.T, sim *sgsim.Simulator, settings, messageID string) []string {
	t.Helper()
	var out []string
	for _, p := range sim.Posts(messageID) {
		evs, err := receive(sim, settings, p)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range evs {
			var pl map[string]any
			_ = json.Unmarshal(e.Payload, &pl)
			if pl["messageId"] != messageID {
				t.Fatalf("event for %v, not %s", pl["messageId"], messageID)
			}
			out = append(out, e.Name)
		}
	}
	return out
}

func TestContractSuite(t *testing.T) {
	sim := sgsim.New()
	defer sim.Close()
	contracttest.Run(t, open(t, sim, sim.Settings()), contracttest.Options{
		Domain: "ledgerly.test", Unverified: "elsewhere.test", To: "dana@example.com", Bounce: "bounce@example.com",
		Verify: func(d string) error { sim.Verify(d); return nil },
		Events: func(id string) ([]string, error) { return names(t, sim, sim.Settings(), id), nil },
	})
}

type results struct{ Results []mailbulk.Result }

func send(t *testing.T, call contracttest.Caller, key string, to ...string) (results, error) {
	t.Helper()
	var rs []map[string]any
	for i, a := range to {
		rs = append(rs, map[string]any{"key": key + "-" + string(rune('a'+i)), "to": a, "name": []string{"Dana", "Lee <&>"}[i%2], "merge": map[string]string{"plan": "Team"},
			"headers": map[string]string{"List-Unsubscribe": "<https://ledgerly.test/u/1>", "List-Unsubscribe-Post": "List-Unsubscribe=One-Click"}})
	}
	raw, err := call("send", map[string]any{"key": key, "from": "news@ledgerly.test", "fromName": "Ledgerly", "replyTo": "hello@ledgerly.test",
		"subject": "Hi {{name}}", "text": "{{name}}, your plan: {{ plan }}", "html": "<p>{{name}} & {{plan}}</p>", "tags": []string{"spring sale"}, "recipients": rs})
	var out results
	_ = json.Unmarshal(raw, &out)
	return out, err
}

// One mail/send with a personalization per recipient, whose
// substitutions merge the bodies as mailbulk.Merge does (HTML escaped in
// the HTML body), with its headers, the reply-to, the category, the key
// in custom args and click tracking off.
func TestSendShape(t *testing.T) {
	sim := sgsim.New()
	defer sim.Close()
	sim.Verify("ledgerly.test")
	call := open(t, sim, sim.Settings())
	r, err := send(t, call, "s1", "dana@example.com", "lee@example.com")
	if err != nil || len(r.Results) != 2 || r.Results[1].Status != mailbulk.Accepted {
		t.Fatal(r, err)
	}
	ms := sim.Messages()
	if len(ms) != 2 || ms[0].XMessageID != ms[1].XMessageID {
		t.Fatal(ms)
	}
	m, l := ms[0], ms[1]
	if m.ID != r.Results[0].MessageID || l.ID != r.Results[1].MessageID || m.To != "dana@example.com" || m.Name != "Dana" || m.Subject != "Hi Dana" ||
		m.Text != "Dana, your plan: Team" || m.HTML != "<p>Dana & Team</p>" || l.Text != "Lee <&>, your plan: Team" || l.HTML != "<p>Lee &lt;&amp;&gt; & Team</p>" ||
		m.ReplyTo != "hello@ledgerly.test" || m.Headers["List-Unsubscribe-Post"] != "List-Unsubscribe=One-Click" || m.CustomArgs["axiomKey"] != "s1-a" ||
		m.Categories[0] != "spring sale" || m.From != "news@ledgerly.test" || m.FromName != "Ledgerly" || m.ClickTracking {
		t.Fatalf("%+v\n%+v", m, l)
	}
}

// A bad address is rejected alone and the rest go; a 429 is the call's
// rate limit; a key without mail.send, or a wrong one, is auth, not
// retried.
func TestRefusals(t *testing.T) {
	sim := sgsim.New()
	defer sim.Close()
	sim.Verify("ledgerly.test")
	call := open(t, sim, sim.Settings())
	r, err := send(t, call, "i1", "not an address", "lee@example.com")
	if err != nil || r.Results[0].Status != mailbulk.Rejected || r.Results[1].Status != mailbulk.Accepted {
		t.Fatal(r, err)
	}
	sim.Throttle(true)
	if _, err := send(t, call, "i2", "kim@example.com"); contracttest.Code(err) != connectors.CodeRateLimited {
		t.Fatal(err)
	}
	sim.Throttle(false)
	bad := strings.Replace(sim.Settings(), sim.APIKey, "SG.wrong", 1)
	_, err = open(t, sim, bad)("check", map[string]any{})
	if ce := connectors.AsError(err); ce == nil || ce.Code != connectors.CodeAuth || ce.Retryable() {
		t.Fatal(err)
	}
	sim.Scopes = []string{"whitelabel.read"}
	if _, err := call("check", map[string]any{}); contracttest.Code(err) != connectors.CodeAuth {
		t.Fatal(err)
	}
}

// A domain whose records are not yet valid gives its three CNAMEs; an
// unknown one none.
func TestIdentities(t *testing.T) {
	sim := sgsim.New()
	defer sim.Close()
	sim.Add("pending.test")
	call := open(t, sim, sim.Settings())
	var id mailbulk.Identity
	raw, err := call("identity.status", map[string]any{"domain": "pending.test"})
	_ = json.Unmarshal(raw, &id)
	if err != nil || id.Verified || id.DKIM != "pending" || len(id.Records) != 3 || id.Records[0].Purpose != "mailFrom" || id.Records[1].Name != "s1._domainkey.pending.test" || id.Records[1].Type != "CNAME" {
		t.Fatal(id, err)
	}
	raw, err = call("identity.status", map[string]any{"domain": "unknown.test"})
	_ = json.Unmarshal(raw, &id)
	if err != nil || id.Verified || id.DKIM != "none" || len(id.Records) != 0 {
		t.Fatal(id, err)
	}
}

// The registrar makes one signed event webhook, replacing one for the
// same URL, and keeps its public key; posts verify with it and become
// events with stable ids; a drop and a block are bounces; a post signed
// by another key, or unsigned, is auth; Update and Unregister follow.
func TestRegisterAndReceive(t *testing.T) {
	sim := sgsim.New()
	defer sim.Close()
	sim.Verify("ledgerly.test")
	reg := sendgrid.Impl(sim.Options()).Register
	hook := "https://axiom.test/hooks/cx/h1"
	if _, _, err := reg.Register(ctx(), conn(sim.Settings()), hook, []string{"Delivery"}); err != nil {
		t.Fatal(err)
	}
	r1, key, err := reg.Register(ctx(), conn(sim.Settings()), hook, nil)
	if err != nil || key == "" || len(sim.Webhooks()) != 1 || r1.ID == "" {
		t.Fatal(r1, key, err, sim.Webhooks())
	}
	if w := sim.Webhooks()[0]; !w.Enabled || !w.Dropped || !w.SpamReport || !w.Click {
		t.Fatalf("%+v", w)
	}
	var st sendgrid.Settings
	_ = json.Unmarshal([]byte(sim.Settings()), &st)
	st.HookSecret = key
	raw, _ := json.Marshal(st)
	settings := string(raw)

	r, _ := send(t, open(t, sim, settings), "r1", "Dana@Example.com", "complaint@example.com", "suppressed@example.com", "blocked@example.com")
	id := r.Results[0].MessageID
	_ = sim.Open(id)
	_ = sim.Click(id, "https://ledgerly.test/pricing")
	ps := sim.Posts(id)
	if len(ps) != 3 {
		t.Fatal(len(ps))
	}
	var got []string
	for _, p := range ps {
		evs, err := receive(sim, settings, p)
		if err != nil || len(evs) != 1 {
			t.Fatal(evs, err)
		}
		var pl map[string]any
		_ = json.Unmarshal(evs[0].Payload, &pl)
		if pl["messageId"] != id || pl["to"] != "dana@example.com" || !strings.HasPrefix(evs[0].ID, "c1-") || strings.ContainsAny(evs[0].ID, ".:") {
			t.Fatal(evs[0].ID, pl)
		}
		if evs[0].Name == "clicked" && pl["url"] != "https://ledgerly.test/pricing" {
			t.Fatal(pl)
		}
		again, _ := receive(sim, settings, p)
		if again[0].ID != evs[0].ID {
			t.Fatal("a repeated post changed its id")
		}
		got = append(got, evs[0].Name)
	}
	if strings.Join(got, ",") != "delivered,opened,clicked" {
		t.Fatal(got)
	}
	if n := names(t, sim, settings, r.Results[1].MessageID); strings.Join(n, ",") != "delivered,complained" {
		t.Fatal(n)
	}
	for i, want := range map[int]string{2: "permanent", 3: "transient"} {
		evs, err := receive(sim, settings, sim.Posts(r.Results[i].MessageID)[0])
		var pl map[string]any
		_ = json.Unmarshal(evs[0].Payload, &pl)
		if err != nil || evs[0].Name != "bounced" || pl["type"] != want || pl["reason"] == "" {
			t.Fatal(i, evs, pl, err)
		}
	}
	if _, err := receive(sim, sim.Settings(), ps[0]); contracttest.Code(err) != connectors.CodeAuth {
		t.Fatalf("another key: %v", err)
	}
	if _, err := receive(sim, settings, sgsim.Post{Body: ps[0].Body}); contracttest.Code(err) != connectors.CodeAuth {
		t.Fatalf("unsigned: %v", err)
	}
	tampered := sgsim.Post{Header: ps[0].Header, Body: []byte(strings.Replace(string(ps[0].Body), "delivered", "spamreport", 1))}
	if _, err := receive(sim, settings, tampered); contracttest.Code(err) != connectors.CodeAuth {
		t.Fatalf("tampered: %v", err)
	}
	if _, _, err := reg.Update(ctx(), conn(settings), r1, hook+"x", []string{"Bounce"}); err != nil || sim.Webhooks()[0].URL != hook+"x" || sim.Webhooks()[0].Open {
		t.Fatal(err, sim.Webhooks())
	}
	if err := reg.Unregister(ctx(), conn(settings), r1); err != nil || len(sim.Webhooks()) != 0 {
		t.Fatal(err)
	}
	if err := reg.Unregister(ctx(), conn(settings), r1); err != nil {
		t.Fatal("gone already is fine:", err)
	}
}

func TestMetadata(t *testing.T) {
	if p := connectors.CheckType(sendgrid.Type(), func(ref string) (connectors.Contract, bool) {
		return mailbulk.Contract(), ref == mailbulk.ContractRef
	}); len(p) > 0 {
		t.Fatal(p)
	}
}
