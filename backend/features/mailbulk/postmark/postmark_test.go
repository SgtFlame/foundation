package postmark_test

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
	"github.com/SgtFlame/foundation/backend/features/mailbulk/postmark"
	"github.com/SgtFlame/foundation/backend/features/mailbulk/postmark/pmsim"
)

func ctx() adapter.Context {
	return adapter.Context{Context: context.Background(), Contract: mailbulk.ContractRef, Args: features.ServiceArgs{Ctx: context.Background(), Principal: features.Principal{TenantID: 1}}}
}

func conn(settings string) adapter.Connection {
	return adapter.Connection{ID: "c1", Type: postmark.TypeID, Tenant: 1, Settings: json.RawMessage(settings)}
}

func open(t *testing.T, sim *pmsim.Simulator, settings string) contracttest.Caller {
	t.Helper()
	sess, err := postmark.Impl(sim.Options()).Open(ctx(), conn(settings))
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

func receive(sim *pmsim.Simulator, settings string, d pmsim.Delivery) ([]adapter.Event, error) {
	return postmark.Impl(sim.Options()).Receive.Receive(ctx(), conn(settings), adapter.Callback{Method: "POST", Header: d.Header, Body: d.Body, ReceivedAt: time.Now()})
}

func names(t *testing.T, sim *pmsim.Simulator, settings, messageID string) []string {
	t.Helper()
	var out []string
	for _, d := range sim.Records(messageID) {
		evs, err := receive(sim, settings, d)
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
	sim := pmsim.New()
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
		rs = append(rs, map[string]any{"key": key + "-" + string(rune('a'+i)), "to": a, "name": "Dana", "merge": map[string]string{"plan": "Team"},
			"headers": map[string]string{"List-Unsubscribe": "<https://ledgerly.test/u/1>", "List-Unsubscribe-Post": "List-Unsubscribe=One-Click"}})
	}
	raw, err := call("send", map[string]any{"key": key, "from": "news@ledgerly.test", "fromName": "Ledgerly", "replyTo": "hello@ledgerly.test",
		"subject": "Hi {{name}}", "text": "Your plan: {{plan}}", "html": "<p>{{name}} & {{plan}}</p>", "tags": []string{"spring sale"}, "recipients": rs})
	var out results
	_ = json.Unmarshal(raw, &out)
	return out, err
}

// One batch call with a message per recipient, merged, on the broadcast
// stream, with its headers, the reply-to, the tag and the key in Metadata.
func TestSendShape(t *testing.T) {
	sim := pmsim.New()
	defer sim.Close()
	sim.Verify("ledgerly.test")
	call := open(t, sim, sim.Settings())
	r, err := send(t, call, "s1", "dana@example.com", "lee@example.com")
	if err != nil || len(r.Results) != 2 || r.Results[1].Status != mailbulk.Accepted {
		t.Fatal(r, err)
	}
	ms := sim.Messages()
	if len(ms) != 2 {
		t.Fatal(ms)
	}
	m := ms[0]
	hs := map[string]string{}
	for _, h := range m.Headers {
		hs[h.Name] = h.Value
	}
	if m.ID != r.Results[0].MessageID || m.To != `"Dana" <dana@example.com>` || m.Subject != "Hi Dana" || m.TextBody != "Your plan: Team" || m.HtmlBody != "<p>Dana &amp; Team</p>" && m.HtmlBody != "<p>Dana & Team</p>" ||
		m.MessageStream != "broadcast" || m.ReplyTo != "hello@ledgerly.test" || hs["List-Unsubscribe-Post"] != "List-Unsubscribe=One-Click" ||
		m.Metadata["axiomKey"] != "s1-a" || m.Tag != "spring sale" || m.From != `"Ledgerly" <news@ledgerly.test>` || m.TrackLinks != "None" {
		t.Fatalf("%+v", m)
	}
}

// An inactive (suppressed) recipient is rejected alone; a 429 is the
// call's rate limit, so the job tries again; a bad server token is auth,
// not retried; identity.status without the account token is invalid.
func TestRefusals(t *testing.T) {
	sim := pmsim.New()
	defer sim.Close()
	sim.Verify("ledgerly.test")
	call := open(t, sim, sim.Settings())
	r, err := send(t, call, "i1", "inactive@example.com", "lee@example.com")
	if err != nil || r.Results[0].Status != mailbulk.Rejected || !strings.Contains(r.Results[0].Reason, "406") || r.Results[1].Status != mailbulk.Accepted {
		t.Fatal(r, err)
	}
	sim.Throttle(true)
	if _, err := send(t, call, "i2", "kim@example.com"); contracttest.Code(err) != connectors.CodeRateLimited {
		t.Fatal(err)
	}
	sim.Throttle(false)
	bad := strings.Replace(sim.Settings(), sim.ServerToken, "wrong", 1)
	_, err = open(t, sim, bad)("check", map[string]any{})
	if ce := connectors.AsError(err); ce == nil || ce.Code != connectors.CodeAuth || ce.Retryable() {
		t.Fatal(err)
	}
	noAccount := strings.Replace(sim.Settings(), sim.AccountToken, "", 1)
	if _, err := open(t, sim, noAccount)("identity.status", map[string]any{"domain": "ledgerly.test"}); contracttest.Code(err) != connectors.CodeInvalid {
		t.Fatal(err)
	}
}

// A domain waiting for DKIM gives its TXT and Return-Path records; an
// unknown one none.
func TestIdentities(t *testing.T) {
	sim := pmsim.New()
	defer sim.Close()
	sim.Add("pending.test")
	call := open(t, sim, sim.Settings())
	var id mailbulk.Identity
	raw, err := call("identity.status", map[string]any{"domain": "pending.test"})
	_ = json.Unmarshal(raw, &id)
	if err != nil || id.Verified || id.DKIM != "pending" || len(id.Records) != 2 || id.Records[0].Name != "20261211pm._domainkey.pending.test" || id.Records[1].Value != "pm.mtasv.net" {
		t.Fatal(id, err)
	}
	raw, err = call("identity.status", map[string]any{"domain": "unknown.test"})
	_ = json.Unmarshal(raw, &id)
	if err != nil || id.Verified || id.DKIM != "none" || len(id.Records) != 0 {
		t.Fatal(id, err)
	}
}

// The registrar makes one webhook with a secret header, replacing one for
// the same URL; records then carry that header and become events with
// stable ids; a wrong secret is auth; Update and Unregister follow.
func TestRegisterAndReceive(t *testing.T) {
	sim := pmsim.New()
	defer sim.Close()
	sim.Verify("ledgerly.test")
	reg := postmark.Impl(sim.Options()).Register
	hook := "https://axiom.test/hooks/cx/h1"
	if _, _, err := reg.Register(ctx(), conn(sim.Settings()), hook, []string{"Delivery"}); err != nil {
		t.Fatal(err)
	}
	r1, secret, err := reg.Register(ctx(), conn(sim.Settings()), hook, []string{"Delivery", "Bounce", "Complaint", "Open", "Click"})
	if err != nil || secret == "" || len(sim.Webhooks()) != 1 || r1.ID == "" {
		t.Fatal(r1, secret, err, sim.Webhooks())
	}
	w := sim.Webhooks()[0]
	if w.MessageStream != "broadcast" || !w.Triggers.SpamComplaint.Enabled || w.HttpHeaders[0].Value != secret {
		t.Fatalf("%+v", w)
	}
	var st postmark.Settings
	_ = json.Unmarshal([]byte(sim.Settings()), &st)
	st.HookSecret = secret
	raw, _ := json.Marshal(st)
	settings := string(raw)

	r, _ := send(t, open(t, sim, settings), "r1", "Dana@Example.com", "complaint@example.com")
	id := r.Results[0].MessageID
	_ = sim.Open(id)
	_ = sim.Click(id, "https://ledgerly.test/pricing")
	ds := sim.Records(id)
	if len(ds) != 3 {
		t.Fatal(len(ds))
	}
	var got []string
	for _, d := range ds {
		evs, err := receive(sim, settings, d)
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
		again, _ := receive(sim, settings, d)
		if again[0].ID != evs[0].ID {
			t.Fatal("a repeated record changed its id")
		}
		got = append(got, evs[0].Name)
	}
	if strings.Join(got, ",") != "delivered,opened,clicked" {
		t.Fatal(got)
	}
	if n := names(t, sim, settings, r.Results[1].MessageID); strings.Join(n, ",") != "delivered,complained" {
		t.Fatal(n)
	}
	if _, err := receive(sim, sim.Settings(), ds[0]); contracttest.Code(err) != connectors.CodeAuth {
		t.Fatalf("wrong secret: %v", err)
	}
	if _, _, err := reg.Update(ctx(), conn(settings), r1, hook+"x", []string{"Bounce"}); err != nil || sim.Webhooks()[0].Url != hook+"x" || sim.Webhooks()[0].Triggers.Open.Enabled {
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
	if p := connectors.CheckType(postmark.Type(), func(ref string) (connectors.Contract, bool) {
		return mailbulk.Contract(), ref == mailbulk.ContractRef
	}); len(p) > 0 {
		t.Fatal(p)
	}
}
