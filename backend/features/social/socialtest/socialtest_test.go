package socialtest_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/social"
	"github.com/SgtFlame/foundation/backend/features/social/contracttest"
	"github.com/SgtFlame/foundation/backend/features/social/socialtest"
)

func ctxFor(contract string) adapter.Context {
	return adapter.Context{Context: context.Background(), Contract: contract, Args: features.ServiceArgs{Ctx: context.Background(), Principal: features.Principal{TenantID: 1}}}
}

func open(t *testing.T, s *socialtest.Server, conn, settings string) adapter.Session {
	t.Helper()
	sess, err := s.Impl().Open(ctxFor(social.ContractRef), adapter.Connection{ID: conn, Type: socialtest.TypeID, Tenant: 1, Settings: json.RawMessage(settings)})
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
	sess := open(t, socialtest.New(), "c1", `{"handle":"axiom","name":"Axiom"}`)
	control := caller(sess, socialtest.ControlRef)
	contracttest.Run(t, caller(sess, social.ContractRef), contracttest.Options{Engage: func(id string) error {
		_, err := control("engage", map[string]any{"id": id, "likes": 2, "reposts": 1})
		return err
	}, Insights: func(day string, followers int) error {
		_, err := control("insights", map[string]any{"day": day, "followers": followers})
		return err
	}})
}

// Connections naming one network share it; another account cannot delete
// a post; a post taken down is missing; faults fail the next calls.
func TestSharedNetworkAndControl(t *testing.T) {
	s := socialtest.New()
	a := caller(open(t, s, "c1", `{"network":"town","handle":"axiom"}`), social.ContractRef)
	b := caller(open(t, s, "c2", `{"network":"town","handle":"maya","maxLength":10}`), social.ContractRef)
	control := caller(open(t, s, "c1", `{"network":"town","handle":"axiom"}`), socialtest.ControlRef)
	raw, err := a("post.create", map[string]any{"key": "k1", "text": "Launch day"})
	if err != nil {
		t.Fatal(err)
	}
	var p social.Post
	_ = json.Unmarshal(raw, &p)
	if _, err := b("post.delete", map[string]any{"id": p.ID}); contracttest.Code(err) != connectors.CodeInvalid {
		t.Fatalf("another account deleted the post: %v", err)
	}
	if _, err := b("post.create", map[string]any{"key": "k2", "text": "eleven char"}); contracttest.Code(err) != connectors.CodeInvalid {
		t.Fatalf("maxLength 10 took 11 characters: %v", err)
	}
	if _, err := b("post.create", map[string]any{"key": "k3", "text": "hi", "images": []any{map[string]any{"name": "a.txt", "contentType": "text/plain", "data": "aGk="}}}); contracttest.Code(err) != connectors.CodeInvalid {
		t.Fatalf("a text file as an image: %v", err)
	}
	if _, err := control("engage", map[string]any{"id": p.ID, "impressions": 100, "clicks": 4}); err != nil {
		t.Fatal(err)
	}
	raw, _ = b("post.metrics", map[string]any{"ids": []string{p.ID, "p-404"}})
	var m struct {
		Metrics []social.Metrics
		Missing []string
	}
	_ = json.Unmarshal(raw, &m)
	if len(m.Metrics) != 1 || *m.Metrics[0].Impressions != 100 || *m.Metrics[0].Clicks != 4 || len(m.Missing) != 1 {
		t.Fatalf("metrics: %s", raw)
	}
	if _, err := control("fail", map[string]any{"operation": "post.create", "times": 2, "kind": "rateLimited"}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if _, err := a("post.create", map[string]any{"key": "k4", "text": "retry me"}); contracttest.Code(err) != connectors.CodeRateLimited {
			t.Fatalf("call %d: %v, want rateLimited", i, err)
		}
	}
	if _, err := a("post.create", map[string]any{"key": "k4", "text": "retry me"}); err != nil {
		t.Fatalf("the third call: %v", err)
	}
	if _, err := control("takeDown", map[string]any{"id": p.ID}); err != nil {
		t.Fatal(err)
	}
	raw, _ = a("post.metrics", map[string]any{"ids": []string{p.ID}})
	if !strings.Contains(string(raw), `"missing":["`+p.ID+`"]`) {
		t.Fatalf("a post taken down: %s", raw)
	}
	raw, _ = control("state", map[string]any{})
	if !strings.Contains(string(raw), `"gone":"takenDown"`) || !strings.Contains(string(raw), `"by":"axiom"`) || !strings.HasPrefix(string(raw), `{"posts":[{"post":{"id":"p-2"`) {
		t.Fatalf("state: %s", raw)
	}
}

func TestMetadata(t *testing.T) {
	for _, c := range []connectors.Contract{social.Contract(), socialtest.ControlContract()} {
		if probs := connectors.CheckContract(c); len(probs) > 0 {
			t.Fatalf("%s: %v", c.ID, probs)
		}
	}
	if probs := connectors.CheckType(socialtest.Type(), func(ref string) (connectors.Contract, bool) {
		for _, c := range []connectors.Contract{social.Contract(), socialtest.ControlContract()} {
			if c.Ref() == ref {
				return c, true
			}
		}
		return connectors.Contract{}, false
	}); len(probs) > 0 {
		t.Fatalf("type: %v", probs)
	}
}
