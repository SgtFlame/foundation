package impl

import (
	"net/http"
	"strings"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/cognition"
	"github.com/SgtFlame/foundation/backend/features/conversation"
	"github.com/SgtFlame/foundation/backend/features/conversation/nodes"
	"github.com/SgtFlame/foundation/backend/features/conversation/services/conversationservice"
	"github.com/SgtFlame/foundation/backend/features/db"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/usage"
)

// A round's debug view has its runs' steps and its model calls with their
// captured text, for its owner alone (forge 15l).
func TestDebugRound(t *testing.T) {
	chat := &fakeChat{}
	s, _ := newTestService(t, chat)
	args := features.ServiceArgs{Principal: features.LocalPrincipal()}
	round := collect(s.Send(conversationservice.SendArgs{ServiceArgs: args, Text: "hello"}))[conversationservice.EventDone][0].Round

	// The reply's calls name the run and the node they were made for
	meta := chat.got[0].Meta
	if meta.RoundID != round.ID || meta.RunID == 0 || meta.NodeID == "" {
		t.Fatalf("the reply's meta %+v", meta)
	}
	for i, captured := range []bool{true, false} {
		rec := usage.Record{Tenanted: db.Tenanted{TenantID: 1}, UserID: 1, Feature: "chat", ConversationID: round.ConversationID, RoundID: round.ID, RunID: meta.RunID, ToolCount: i + 1, Captured: captured}
		if err := s.db.Create(&rec).Error; err != nil {
			t.Fatal(err)
		}
		if captured {
			if err := s.db.Create(&usage.Capture{Tenanted: db.Tenanted{TenantID: 1}, RecordID: rec.ID, System: "Be helpful."}).Error; err != nil {
				t.Fatal(err)
			}
		}
	}

	got := s.DebugRound(conversationservice.DebugRoundArgs{ServiceArgs: args, RoundID: round.ID})
	if got.Common.Code != http.StatusOK || got.Round.ID != round.ID || len(got.Runs) == 0 {
		t.Fatalf("debug = %+v", got)
	}
	if len(got.Calls) != 2 || got.Calls[0].Capture == nil || got.Calls[0].Capture.System != "Be helpful." || got.Calls[1].Capture != nil || got.Calls[1].Record.ToolCount != 2 {
		t.Fatalf("calls %+v", got.Calls)
	}
	reply := false
	for _, step := range got.Steps {
		reply = reply || step.NodeType == conversationnodes.ReplyID && step.NodeID == meta.NodeID && strings.Contains(step.Inputs, "Be helpful.")
	}
	if !reply {
		t.Fatalf("no reply step with its prompt in %+v", got.Steps)
	}

	other := args
	other.Principal.UserID = 99
	if resp := s.DebugRound(conversationservice.DebugRoundArgs{ServiceArgs: other, RoundID: round.ID}); resp.Common.Code != http.StatusNotFound {
		t.Fatalf("another person's round: %+v", resp.Common)
	}
}

// Owning a conversation is not enough: it takes conversation.debug on the
// tenant, which administrators and owners hold.
func TestDebugRoundNeedsItsPermission(t *testing.T) {
	s, _ := newTestService(t, &fakeChat{})
	if err := db.Migrate(s.db, authz.Models()...); err != nil {
		t.Fatal(err)
	}
	reg := extensions.NewRegistry()
	authz.Contribute(reg)
	conversation.ContributeAccess(reg)
	pol := authz.NewPolicy(s.db, reg)
	for user, role := range map[uint64]uint64{7: authz.RoleEditor, 8: authz.RoleAdmin} {
		if err := s.db.Create(&authz.RoleGrant{UserID: user, RoleID: role, Resource: "tenant:1"}).Error; err != nil {
			t.Fatal(err)
		}
	}
	pol.Changed()
	authz.Install(pol)
	t.Cleanup(func() { authz.Install(nil) })
	for user, code := range map[uint64]uint16{7: http.StatusForbidden, 8: http.StatusOK} {
		args := features.ServiceArgs{Principal: features.Principal{Kind: features.PrincipalUser, UserID: user, TenantID: 1}}
		c := conversation.Conversation{Tenanted: db.Tenanted{TenantID: 1}, Owned: db.Owned{OwnerID: user}}
		if err := s.db.Create(&c).Error; err != nil {
			t.Fatal(err)
		}
		round := conversation.Round{Tenanted: c.Tenanted, Owned: c.Owned, ConversationID: c.ID, Text: "hi", Status: 200}
		if err := s.db.Create(&round).Error; err != nil {
			t.Fatal(err)
		}
		if got := s.DebugRound(conversationservice.DebugRoundArgs{ServiceArgs: args, RoundID: round.ID}); uint16(got.Common.Code) != code {
			t.Errorf("user %d: %+v, want %d", user, got.Common, code)
		}
	}
}

func TestCutSteps(t *testing.T) {
	long := `{"text":"` + strings.Repeat("x", 2000) + `"}`
	steps := []cognition.Step{{Inputs: long, Outputs: long}, {Inputs: `{"a":1}`, Outputs: long}}
	cutSteps(steps, 4500)
	if steps[0].Inputs != long || steps[0].Outputs != long || steps[1].Inputs != `{"a":1}` || !strings.Contains(steps[1].Outputs, `"$truncated":2011`) {
		t.Fatalf("steps %+v", steps)
	}
}
