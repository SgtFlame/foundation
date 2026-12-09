package bulktest_test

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
	"github.com/SgtFlame/foundation/backend/features/mailbulk/bulktest"
	"github.com/SgtFlame/foundation/backend/features/mailbulk/contracttest"
)

func ctxFor(contract string) adapter.Context {
	return adapter.Context{Context: context.Background(), Contract: contract, Args: features.ServiceArgs{Ctx: context.Background(), Principal: features.Principal{TenantID: 1}}}
}

func open(t *testing.T, s *bulktest.Server, conn, settings string) adapter.Session {
	t.Helper()
	sess, err := s.Impl().Open(ctxFor(mailbulk.ContractRef), adapter.Connection{ID: conn, Type: bulktest.TypeID, Tenant: 1, Settings: json.RawMessage(settings)})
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

type state struct {
	Messages []struct {
		MessageID, Key, From, To, Subject, Text, HTML string
		Headers                                       map[string]string
		Events                                        []string
	}
	Suppressed []string
	Faults     []struct{ Operation string }
}

func read(t *testing.T, control contracttest.Caller) state {
	t.Helper()
	raw, err := control("state", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	var st state
	_ = json.Unmarshal(raw, &st)
	return st
}

func TestContractSuite(t *testing.T) {
	sess := open(t, bulktest.New(), "c1", `{}`)
	control := caller(sess, bulktest.ControlRef)
	contracttest.Run(t, caller(sess, mailbulk.ContractRef), contracttest.Options{
		Domain: "ledgerly.test", Unverified: "elsewhere.test", To: "dana@example.com", Bounce: "nobody@bounce.test",
		Verify: func(d string) error { _, err := control("verify", map[string]any{"domain": d}); return err },
		Events: func(id string) ([]string, error) {
			for _, m := range read(t, control).Messages {
				if m.MessageID == id {
					return m.Events, nil
				}
			}
			return nil, nil
		},
	})
}

// Merge fields fill the subject and bodies (HTML-escaped there), headers
// travel per recipient, a permanent bounce and a complaint suppress the
// address, and Watch raises each event once, resuming after its cursor.
func TestSendEventsAndSuppression(t *testing.T) {
	s := bulktest.New()
	a := caller(open(t, s, "c1", `{"account":"acme","domains":"ledgerly.test"}`), mailbulk.ContractRef)
	control := caller(open(t, s, "c2", `{"account":"acme"}`), bulktest.ControlRef)
	raw, err := a("send", map[string]any{"key": "b1", "from": "news@ledgerly.test", "fromName": "Ledgerly", "subject": "Hi {{name}}", "text": "Plan {{plan}}", "html": "<b>{{name}}</b>",
		"recipients": []map[string]any{{"key": "k1", "to": "dana@example.com", "name": "Dana <D>", "merge": map[string]string{"plan": "Team"}, "headers": map[string]string{"List-Unsubscribe": "<https://x/u/1>"}}, {"key": "k2", "to": "lee@complaint.test"}}})
	if err != nil {
		t.Fatal(err)
	}
	st := read(t, control)
	if len(st.Messages) != 2 {
		t.Fatalf("messages %+v (%s)", st.Messages, raw)
	}
	dana := st.Messages[1]
	if dana.Subject != "Hi Dana <D>" || dana.Text != "Plan Team" || dana.HTML != "<b>Dana &lt;D&gt;</b>" || dana.Headers["List-Unsubscribe"] != "<https://x/u/1>" || dana.From != "Ledgerly <news@ledgerly.test>" {
		t.Fatalf("dana got %+v", dana)
	}
	if strings.Join(st.Messages[0].Events, ",") != "delivered,complained" || len(st.Suppressed) != 1 || st.Suppressed[0] != "lee@complaint.test" {
		t.Fatalf("complaint: %+v %v", st.Messages[0], st.Suppressed)
	}
	if _, err := control("bounce", map[string]any{"messageId": dana.MessageID}); err != nil {
		t.Fatal(err)
	}
	raw, _ = a("send", map[string]any{"key": "b2", "from": "news@ledgerly.test", "subject": "Again", "text": "x", "recipients": []map[string]any{{"key": "k3", "to": "dana@example.com"}}})
	if !strings.Contains(string(raw), "suppression list") {
		t.Fatalf("a bounced address was sent to: %s", raw)
	}
	if _, err := control("fail", map[string]any{"operation": "send", "kind": "rateLimited"}); err != nil {
		t.Fatal(err)
	}
	if _, err := a("send", map[string]any{"key": "b3", "from": "news@ledgerly.test", "subject": "x", "text": "x", "recipients": []map[string]any{{"key": "k4", "to": "x@example.com"}}}); contracttest.Code(err) != connectors.CodeRateLimited {
		t.Fatalf("fault: %v", err)
	}

	w := open(t, s, "c1", `{"account":"acme"}`).(adapter.Watcher)
	collect := func(cursor json.RawMessage) ([]adapter.Event, json.RawMessage) {
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		defer cancel()
		c := ctxFor(mailbulk.ContractRef)
		c.Context = ctx
		var evs []adapter.Event
		last := cursor
		_ = w.Watch(c, cursor, func(e adapter.Event) error { evs = append(evs, e); last = e.Cursor; return nil })
		return evs, last
	}
	evs, cur := collect(nil)
	names := []string{}
	for _, e := range evs {
		names = append(names, e.Name)
	}
	if strings.Join(names, ",") != "delivered,delivered,complained,bounced" {
		t.Fatalf("events %v", names)
	}
	_, _ = control("open", map[string]any{"messageId": dana.MessageID})
	evs, _ = collect(cur)
	if len(evs) != 1 || evs[0].Name != "opened" {
		t.Fatalf("after the cursor: %+v", evs)
	}
}

// The contract and the test server pass the connectors' checks.
func TestMetadata(t *testing.T) {
	if p := connectors.CheckContract(mailbulk.Contract()); len(p) > 0 {
		t.Fatal(p)
	}
	if p := connectors.CheckContract(bulktest.ControlContract()); len(p) > 0 {
		t.Fatal(p)
	}
}
