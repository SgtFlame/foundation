package communitytest_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/community"
	"github.com/SgtFlame/foundation/backend/features/community/communitytest"
	"github.com/SgtFlame/foundation/backend/features/community/contracttest"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
)

func open(t *testing.T, s *communitytest.Server, site string) (contracttest.Caller, contracttest.Caller) {
	t.Helper()
	ctx := adapter.Context{Context: context.Background(), Args: features.ServiceArgs{Ctx: context.Background(), Principal: features.Principal{TenantID: 1}}}
	sess, err := s.Impl().Open(ctx, adapter.Connection{ID: "c1", Type: communitytest.TypeID, Tenant: 1, Settings: json.RawMessage(`{"site":"` + site + `"}`)})
	if err != nil {
		t.Fatal(err)
	}
	mk := func(contract string) contracttest.Caller {
		return func(op string, args any) (json.RawMessage, error) {
			raw, _ := json.Marshal(args)
			c := ctx
			c.Contract, c.Operation = contract, op
			return sess.Call(c, op, raw)
		}
	}
	return mk(community.ContractRef), mk(communitytest.ControlRef)
}

func id(t *testing.T, ctl contracttest.Caller, op string, args map[string]any) string {
	t.Helper()
	raw, err := ctl(op, args)
	if err != nil {
		t.Fatal(op, err)
	}
	var r struct{ ID string }
	_ = json.Unmarshal(raw, &r)
	return r.ID
}

func TestContractSuite(t *testing.T) {
	s := communitytest.New()
	s.Now = func() time.Time { return time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC) }
	call, ctl := open(t, s, "a")
	launch := id(t, ctl, "post", map[string]any{"title": "Launch HN: Acme (YC W26) – Invoices that chase themselves", "text": "Hi HN, I'm Jane, CTO of Acme.", "link": "https://acme.example", "author": "janedoe", "postedAt": "2026-12-10T15:00:00Z"})
	id(t, ctl, "post", map[string]any{"title": "Show HN: A tiny CRM for cafés", "author": "mo", "postedAt": "2026-12-10T16:00:00Z"})
	id(t, ctl, "post", map[string]any{"title": "Ask HN: What do you use for invoices?", "author": "lee", "postedAt": "2026-12-10T16:00:00Z"})
	hiring := id(t, ctl, "post", map[string]any{"title": "Ask HN: Who is hiring? (December 2026)", "author": "whoishiring", "postedAt": "2026-12-01T16:00:00Z"})
	id(t, ctl, "reply", map[string]any{"parent": hiring, "text": `Brightloop | Remote | Head of sales | <a href="https://brightloop.example">https://brightloop.example</a>`, "author": "bl"})
	id(t, ctl, "reply", map[string]any{"parent": hiring, "text": "Copperline | NYC | Founding engineer", "author": "cl"})
	contracttest.Run(t, call, contracttest.Options{Launch: launch, LaunchWord: "invoices", Since: "2026-12-10",
		Hiring: hiring, Hirer: "whoishiring", Companies: 2, RecentKinds: []string{community.KindLaunch, community.KindShow, community.KindAsk}, Recent: 3, Missing: "999"})
}

type state struct {
	Posts  []community.Post
	Calls  []communitytest.Call
	Faults []struct{ Operation string }
}

// Kinds come from titles, replies take their story's title and count on
// their parent, sites are apart, faults fail the next call, clear empties.
func TestControl(t *testing.T) {
	s := communitytest.New()
	call, ctl := open(t, s, "a")
	p := id(t, ctl, "post", map[string]any{"title": "Show HN: Kettle", "author": "mo"})
	id(t, ctl, "reply", map[string]any{"parent": p, "text": "<p>Nice!<p>See https://x.example/a", "author": "lee"})
	var th community.ThreadResult
	raw, _ := call("thread", map[string]any{"id": p})
	_ = json.Unmarshal(raw, &th)
	if th.Post.Kind != community.KindShow || th.Post.Replies != 1 || th.Replies[0].Title != "Show HN: Kettle" || th.Replies[0].Text != "Nice!\nSee https://x.example/a" || th.Replies[0].Link != "https://x.example/a" || th.Replies[0].Story != p {
		t.Fatalf("%+v", th)
	}
	if _, err := ctl("fail", map[string]any{"operation": "search", "kind": "rateLimited"}); err != nil {
		t.Fatal(err)
	}
	if _, err := call("search", map[string]any{}); contracttest.Code(err) != connectors.CodeRateLimited {
		t.Fatal(err)
	}
	var st state
	raw, _ = ctl("state", map[string]any{})
	_ = json.Unmarshal(raw, &st)
	if len(st.Posts) != 2 || len(st.Calls) != 2 || st.Calls[1].Error != connectors.CodeRateLimited || len(st.Faults) != 0 {
		t.Fatalf("%+v", st)
	}
	_, otherCtl := open(t, s, "b")
	raw, _ = otherCtl("state", map[string]any{})
	_ = json.Unmarshal(raw, &st)
	if len(st.Posts) != 0 {
		t.Fatalf("site b: %+v", st)
	}
	_, _ = ctl("clear", map[string]any{})
	raw, _ = ctl("state", map[string]any{})
	_ = json.Unmarshal(raw, &st)
	if len(st.Posts) != 0 || len(st.Calls) != 0 {
		t.Fatalf("after clear: %+v", st)
	}
}

func TestMetadata(t *testing.T) {
	for _, c := range []connectors.Contract{community.Contract(), communitytest.ControlContract()} {
		if p := connectors.CheckContract(c); len(p) > 0 {
			t.Fatal(c.ID, p)
		}
	}
	if p := connectors.CheckType(communitytest.Type(), func(ref string) (connectors.Contract, bool) {
		switch ref {
		case community.ContractRef:
			return community.Contract(), true
		case communitytest.ControlRef:
			return communitytest.ControlContract(), true
		}
		return connectors.Contract{}, false
	}); len(p) > 0 {
		t.Fatal(p)
	}
}

func TestGoHelpers(t *testing.T) {
	s := communitytest.New()
	id := s.Post(1, "demo", community.Post{Title: "Launch HN: Acme – Invoices", Author: "jane", Text: "<p>Hi HN</p>"})
	if r := s.Reply(1, "demo", id, "sam", "Beta Corp | Remote | https://beta.example"); r == "" {
		t.Fatal("no reply")
	}
	if s.Reply(1, "demo", "999999", "sam", "x") != "" {
		t.Fatal("a reply to no post")
	}
	if len(s.Calls(1, "demo")) != 0 {
		t.Fatal("calls before any call")
	}
}
