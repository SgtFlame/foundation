package impl

import (
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/cognition"
	"github.com/SgtFlame/foundation/backend/features/conversation"
	"github.com/SgtFlame/foundation/backend/features/conversation/services/conversationservice"
	"github.com/SgtFlame/foundation/backend/features/db"
	"github.com/SgtFlame/foundation/backend/features/retrieval"
	"github.com/SgtFlame/foundation/backend/features/tools"
	"github.com/SgtFlame/foundation/backend/features/usage"
)

// leaves gives a round everything a round can leave behind, but its run,
// which it has.
func leaves(t *testing.T, s *service, r conversation.Round) {
	t.Helper()
	tenant := db.Tenanted{TenantID: r.TenantID}
	record := usage.Record{Tenanted: tenant, ConversationID: r.ConversationID, RoundID: r.ID}
	record.ID = features.NewTSID()
	for _, row := range []any{
		&record,
		&usage.Capture{Tenanted: tenant, RecordID: record.ID, Messages: "[]", Reply: "said"},
		&retrieval.RoundSegment{Tenanted: tenant, RoundID: r.ID, Number: 1},
		&tools.ToolCall{Tenanted: tenant, Owned: r.Owned, ConversationID: r.ConversationID, RoundID: r.ID, CallID: "c1"},
		&conversation.ConversationWorkspace{Tenanted: tenant, Owned: r.Owned, ConversationID: r.ConversationID, WorkspaceID: "support"},
	} {
		if err := s.db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
}

// held counts the rows of every table a conversation has rows in.
func held(t *testing.T, s *service) map[string]int64 {
	t.Helper()
	out := map[string]int64{}
	for name, model := range map[string]any{
		"conversations": &conversation.Conversation{}, "rounds": &conversation.Round{}, "shown": &conversation.ConversationWorkspace{},
		"segments": &retrieval.RoundSegment{}, "calls": &tools.ToolCall{}, "runs": &cognition.Run{}, "steps": &cognition.Step{},
		"usage": &usage.Record{}, "captures": &usage.Capture{},
	} {
		var n int64
		if err := s.db.Model(model).Count(&n).Error; err != nil {
			t.Fatal(err)
		}
		out[name] = n
	}
	return out
}

// forge 15n: a deleted conversation is nowhere but in the list of deleted
// ones, only for its owner, until it is restored as it was.
func TestDeleteAndRestore(t *testing.T) {
	s, _ := newTestService(t, &fakeChat{})
	s.changes = conversation.NewChanges()
	ana := features.ServiceArgs{Principal: features.LocalPrincipal()}
	bo := ana
	bo.Principal.UserID = 99
	kept := say(t, s, ana, 0, "invoices for October").ConversationID
	first := say(t, s, ana, 0, "a weekend in Lisbon")
	gone := first.ConversationID
	s.Rename(conversationservice.RenameArgs{ServiceArgs: ana, ConversationID: gone, Title: "Lisbon"})
	branch := s.Branch(conversationservice.BranchArgs{ServiceArgs: ana, RoundID: first.ID}).Conversation.ID
	told := 0
	s.changes.Subscribe(func(conversation.Changed) { told++ })
	del := func(who features.ServiceArgs, id uint64) features.ServiceResponse {
		return s.Delete(conversationservice.DeleteArgs{ServiceArgs: who, ConversationID: id}).Common
	}

	if r := del(bo, gone); r.ErrorCode != "conversation_not_found" {
		t.Errorf("another person's: %+v", r)
	}
	if r := del(ana, gone); r.Code != http.StatusOK {
		t.Fatalf("delete: %+v", r)
	}
	c, _ := s.findIn(ana, s.owned(ana), gone)
	if r := del(ana, gone); r.Code != http.StatusOK {
		t.Errorf("deleting it again: %+v", r)
	}
	if again, _ := s.findIn(ana, s.owned(ana), gone); c.DeletedAt == nil || !again.DeletedAt.Equal(*c.DeletedAt) || told != 1 {
		t.Errorf("deleted at %v, then %v; told %d times", c.DeletedAt, again.DeletedAt, told)
	}

	// Gone everywhere
	if got := order(t, s, conversationservice.ListArgs{ServiceArgs: ana}); !slices.Equal(got, []uint64{branch, kept}) {
		t.Errorf("listed %v", got)
	}
	if got := order(t, s, conversationservice.ListArgs{ServiceArgs: ana, IDs: []uint64{gone}}); got != nil {
		t.Errorf("listed by id %v", got)
	}
	if got := order(t, s, conversationservice.ListArgs{ServiceArgs: ana, Search: "weekend", AllWorkspaces: true}); !slices.Equal(got, []uint64{branch}) {
		t.Errorf("found %v", got)
	}
	if l := s.List(conversationservice.ListArgs{ServiceArgs: ana, IDs: []uint64{branch}}); len(l.Sources) != 0 {
		t.Errorf("the branch names what it came from: %+v", l.Sources)
	}
	for what, r := range map[string]features.ServiceResponse{
		"rounds": s.Rounds(conversationservice.RoundsArgs{ServiceArgs: ana, ConversationID: gone}).Common,
		"rename": s.Rename(conversationservice.RenameArgs{ServiceArgs: ana, ConversationID: gone, Title: "x"}).Common,
		"branch": s.Branch(conversationservice.BranchArgs{ServiceArgs: ana, RoundID: first.ID}).Common,
		"debug":  s.DebugRound(conversationservice.DebugRoundArgs{ServiceArgs: ana, RoundID: first.ID}).Common,
	} {
		if r.ErrorCode != "conversation_not_found" {
			t.Errorf("%s: %+v", what, r)
		}
	}
	if ev := collect(s.Send(conversationservice.SendArgs{ServiceArgs: ana, Text: "more", ConversationID: gone})); len(ev[conversationservice.EventStarted]) != 0 {
		t.Error("a message was sent in it")
	}

	// The deleted ones, the last deleted first, in pages
	del(ana, kept)
	if got := order(t, s, conversationservice.ListArgs{ServiceArgs: ana, Deleted: true}); !slices.Equal(got, []uint64{kept, gone}) {
		t.Errorf("deleted ones %v, want %v", got, []uint64{kept, gone})
	}
	if got := order(t, s, conversationservice.ListArgs{ServiceArgs: ana, Deleted: true, Before: kept}); !slices.Equal(got, []uint64{gone}) {
		t.Errorf("the page after %v", got)
	}
	if got := order(t, s, conversationservice.ListArgs{ServiceArgs: bo, Deleted: true}); got != nil {
		t.Errorf("Bo sees %v", got)
	}

	if r := s.Restore(conversationservice.RestoreArgs{ServiceArgs: bo, ConversationID: gone}); r.Common.ErrorCode != "conversation_not_found" {
		t.Errorf("Bo restores it: %+v", r.Common)
	}
	for range 2 { // idempotent
		if r := s.Restore(conversationservice.RestoreArgs{ServiceArgs: ana, ConversationID: gone}); r.Common.Code != http.StatusOK || r.Conversation.Title != "Lisbon" || r.Conversation.DeletedAt != nil {
			t.Fatalf("restore: %+v", r)
		}
	}
	if say(t, s, ana, gone, "and Porto?").ConversationID != gone {
		t.Error("it does not go on")
	}
	if l := s.List(conversationservice.ListArgs{ServiceArgs: ana, IDs: []uint64{branch}}); l.Sources[gone].Title != "Lisbon" {
		t.Errorf("the branch's source: %+v", l.Sources)
	}
}

// forge 15n: for good, a conversation takes everything said in it along
// and leaves others', and what it cost, alone.
func TestDeleteForGood(t *testing.T) {
	s, _ := newTestService(t, &fakeChat{})
	ana := features.ServiceArgs{Principal: features.LocalPrincipal()}
	leaves(t, s, say(t, s, ana, 0, "invoices for October"))
	one := held(t, s)
	for name, n := range one {
		if n == 0 {
			t.Fatalf("a chat leaves no %s to test", name)
		}
	}
	r := say(t, s, ana, 0, "a weekend in Lisbon")
	leaves(t, s, r)
	forever := conversationservice.DeleteArgs{ServiceArgs: ana, ConversationID: r.ConversationID, Forever: true}

	// Not while a reply is being written, but one a crash left is no reason
	s.db.Model(&conversation.Round{}).Where("id = ?", r.ID).UpdateColumn("status", 0)
	if resp := s.Delete(forever); resp.Common.ErrorCode != "round_running" {
		t.Fatalf("while it runs: %+v", resp.Common)
	}
	s.db.Model(&conversation.Round{}).Where("id = ?", r.ID).UpdateColumn("created_at", time.Now().Add(-roundWall-time.Minute))
	bo := forever
	bo.Principal.UserID = 99
	if resp := s.Delete(bo); resp.Common.ErrorCode != "conversation_not_found" {
		t.Fatalf("another person's: %+v", resp.Common)
	}
	if resp := s.Delete(forever); resp.Common.Code != http.StatusOK {
		t.Fatalf("delete: %+v", resp.Common)
	}
	left := held(t, s)
	if left["usage"] != one["usage"]+1 {
		t.Errorf("%d usage records, want both kept", left["usage"])
	}
	for name, n := range one {
		if name != "usage" && left[name] != n {
			t.Errorf("%d %s left, want %d", left[name], name, n)
		}
	}
	if resp := s.Restore(conversationservice.RestoreArgs{ServiceArgs: ana, ConversationID: r.ConversationID}); resp.Common.ErrorCode != "conversation_not_found" {
		t.Errorf("restored: %+v", resp.Common)
	}
}

// forge 15n: the sweep takes what was deleted long enough ago, of
// everyone, once, and nothing restored meanwhile.
func TestSweep(t *testing.T) {
	s, _ := newTestService(t, &fakeChat{})
	ana := features.ServiceArgs{Principal: features.LocalPrincipal()}
	bo := ana
	bo.Principal.UserID = 99
	kept := say(t, s, ana, 0, "kept").ConversationID
	old := say(t, s, ana, 0, "deleted long ago").ConversationID
	bos := say(t, s, bo, 0, "Bo's, long ago").ConversationID
	recent := say(t, s, ana, 0, "deleted lately").ConversationID
	now := time.Now()
	at := func(id uint64, ago time.Duration) {
		s.db.Model(&conversation.Conversation{}).Where("id = ?", id).UpdateColumn("deleted_at", now.Add(-ago))
	}
	at(old, conversation.KeepDeleted+time.Hour)
	at(bos, conversation.KeepDeleted+time.Hour)
	at(recent, conversation.KeepDeleted-time.Hour)

	// One restored after the sweep read it stays
	c, _ := s.findIn(ana, s.owned(ana), old)
	s.Restore(conversationservice.RestoreArgs{ServiceArgs: ana, ConversationID: old})
	before := now.Add(-conversation.KeepDeleted)
	if removed, err := s.remove(t.Context(), c, &before); removed || err != nil {
		t.Fatalf("removed a restored one: %v %v", removed, err)
	}
	at(old, conversation.KeepDeleted+time.Hour)

	for _, want := range []int{2, 0} {
		if n, err := s.sweep(t.Context(), now); n != want || err != nil {
			t.Fatalf("swept %d (%v), want %d", n, err, want)
		}
	}
	var ids []uint64
	s.db.Model(&conversation.Conversation{}).Order("id").Pluck("id", &ids)
	if !slices.Equal(ids, []uint64{kept, recent}) {
		t.Errorf("left %v, want %v", ids, []uint64{kept, recent})
	}
}
