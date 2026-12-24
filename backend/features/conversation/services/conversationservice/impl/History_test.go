package impl

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/conversation"
	"github.com/SgtFlame/foundation/backend/features/conversation/services/conversationservice"
	"github.com/SgtFlame/foundation/backend/features/db"
	"github.com/SgtFlame/foundation/backend/features/retrieval"
	"github.com/SgtFlame/foundation/backend/features/text"
	"github.com/SgtFlame/foundation/backend/features/tools"
)

// say sends text and returns the round as it ended.
func say(t *testing.T, s *service, args features.ServiceArgs, conversationID uint64, text string) conversation.Round {
	t.Helper()
	ev := collect(s.Send(conversationservice.SendArgs{ServiceArgs: args, Text: text, ConversationID: conversationID}))
	if len(ev[conversationservice.EventDone]) != 1 {
		t.Fatalf("send %q: %+v", text, ev[conversationservice.EventFailed])
	}
	return *ev[conversationservice.EventDone][0].Round
}

func order(t *testing.T, s *service, a conversationservice.ListArgs) []uint64 {
	t.Helper()
	resp := s.List(a)
	if resp.Common.Code != http.StatusOK {
		t.Fatalf("list: %+v", resp.Common)
	}
	var ids []uint64
	for _, c := range resp.Conversations {
		ids = append(ids, c.ID)
	}
	return ids
}

// forge 15m: a name the person gives is kept, whatever the mode graph
// says, and only its owner names a conversation.
func TestRename(t *testing.T) {
	s, _ := newTestService(t, &fakeChat{})
	s.changes = conversation.NewChanges()
	var told []conversation.Changed
	ana := features.ServiceArgs{Principal: features.LocalPrincipal()}
	bo := ana
	bo.Principal.UserID = 99
	c := say(t, s, ana, 0, "hello").ConversationID
	s.changes.Subscribe(func(e conversation.Changed) { told = append(told, e) })

	resp := s.Rename(conversationservice.RenameArgs{ServiceArgs: ana, ConversationID: c, Title: "  Autumn \n launch  "})
	if resp.Common.Code != http.StatusOK || resp.Conversation.Title != "Autumn launch" {
		t.Fatalf("rename: %+v", resp)
	}
	s.Rename(conversationservice.RenameArgs{ServiceArgs: ana, ConversationID: c, Title: "Autumn launch"}) // again changes nothing
	if want := (conversation.Changed{TenantID: ana.Principal.TenantID, OwnerID: ana.Principal.UserID, ConversationID: c}); len(told) != 1 || told[0] != want {
		t.Errorf("told %+v", told)
	}
	// A graph that names it now is not listened to
	conv, _ := s.find(ana, c)
	h := newHost(s, conversationservice.SendArgs{ServiceArgs: ana}, &round{conversation: conversation.Conversation{Model: conv.Model}}, make(chan conversationservice.SendEvent, 4))
	h.SetTitle("A title")
	if conv, _ = s.find(ana, c); conv.Title != "Autumn launch" {
		t.Errorf("the graph renamed it %q", conv.Title)
	}
	for _, bad := range []struct {
		who         features.ServiceArgs
		title, code string
	}{{ana, " \n ", "empty_title"}, {ana, strings.Repeat("é", conversation.MaxTitle+1), "title_too_long"}, {bo, "Mine now", "conversation_not_found"}} {
		if r := s.Rename(conversationservice.RenameArgs{ServiceArgs: bad.who, ConversationID: c, Title: bad.title}); r.Common.ErrorCode != bad.code {
			t.Errorf("%q: %+v, want %s", bad.title, r.Common, bad.code)
		}
	}
}

// forge 15m: the list has the conversation continued last first, pages in
// that order, and finds what a title, message or reply holds.
func TestHistory(t *testing.T) {
	s, _ := newTestService(t, &fakeChat{})
	ana := features.ServiceArgs{Principal: features.LocalPrincipal()}
	bo := ana
	bo.Principal.UserID = 99
	ws := people{ana.Principal.UserID: {"default", "support"}, 99: {"default"}}
	ws.wire(s)
	a := say(t, s, ana, 0, "the 100% wool scarf from Bergen, please").ConversationID
	b := say(t, s, ana, 0, "invoices for October").ConversationID
	c := started(t, s, ana, "support", 0)
	say(t, s, bo, 0, "a wool hat")
	say(t, s, ana, a, "and in green") // continued last

	all := conversationservice.ListArgs{ServiceArgs: ana, AllWorkspaces: true}
	if got := order(t, s, all); !slices.Equal(got, []uint64{a, c, b}) {
		t.Errorf("order %v, want %v", got, []uint64{a, c, b})
	}
	var paged []uint64
	page := all
	page.Limit = 1
	for range 5 {
		ids := order(t, s, page)
		if len(ids) == 0 {
			break
		}
		paged = append(paged, ids...)
		page.Before = ids[len(ids)-1]
	}
	if !slices.Equal(paged, []uint64{a, c, b}) {
		t.Errorf("paged %v", paged)
	}
	// Rounds of the same instant page by id
	at := time.Now()
	s.db.Model(&conversation.Conversation{}).Where("id IN ?", []uint64{a, b, c}).UpdateColumn("last_round_at", at)
	page.Before = c
	if got := order(t, s, page); !slices.Equal(got, []uint64{b}) {
		t.Errorf("after %d: %v", c, got)
	}

	find := func(text string) ([]uint64, map[uint64]string) {
		resp := s.List(conversationservice.ListArgs{ServiceArgs: ana, AllWorkspaces: true, Search: text})
		var ids []uint64
		for _, c := range resp.Conversations {
			ids = append(ids, c.ID)
		}
		return ids, resp.Matches
	}
	if got, m := find("WOOL scarf"); !slices.Equal(got, []uint64{a}) || !strings.HasPrefix(m[a], "the 100% wool scarf") {
		t.Errorf("wool scarf: %v %v", got, m)
	}
	if got, m := find("re: invoices"); !slices.Equal(got, []uint64{b}) || m[b] == "" { // in the reply
		t.Errorf("a reply: %v %v", got, m)
	}
	for text, want := range map[string]int{"100%": 1, "%": 1, "0_ wool": 0, `\`: 0, "a wool hat": 0} {
		if got, _ := find(text); len(got) != want {
			t.Errorf("%q finds %v, want %d", text, got, want)
		}
	}
	s.Rename(conversationservice.RenameArgs{ServiceArgs: ana, ConversationID: c, Title: "Refund rules"})
	if got, m := find("refund"); !slices.Equal(got, []uint64{c}) || m[c] != "" {
		t.Errorf("a title: %v %v", got, m)
	}
	// Only the workspace's own unless all are asked for
	if got := order(t, s, conversationservice.ListArgs{ServiceArgs: ana, Workspace: "support", Search: "wool"}); len(got) != 0 {
		t.Errorf("support finds %v", got)
	}
}

// forge 15m: a branch holds copies of the rounds up to the one it is made
// from, with their sources and tool calls, and the two go their own ways.
func TestBranch(t *testing.T) {
	chat := &fakeChat{}
	s, _ := newTestService(t, chat)
	ana := features.ServiceArgs{Principal: features.LocalPrincipal()}
	bo := ana
	bo.Principal.UserID = 99
	ws := people{ana.Principal.UserID: {"default", "support"}, 99: {"default"}}
	ws.wire(s)
	r1 := say(t, s, ana, 0, "one")
	src := r1.ConversationID
	r2 := say(t, s, ana, src, "two")
	r3 := say(t, s, ana, src, "three")
	s.Rename(conversationservice.RenameArgs{ServiceArgs: ana, ConversationID: src, Title: "Plans"})
	p := ana.Principal
	s.db.Create(&retrieval.RoundSegment{Tenanted: db.TenantOf(p), RoundID: r2.ID, Number: 1, SegmentKey: "k", Title: "Notes"})
	s.db.Create(&retrieval.RoundSegment{Tenanted: db.TenantOf(p), RoundID: r3.ID, Number: 1, SegmentKey: "k", Title: "Later"})
	s.db.Create(&tools.ToolCall{Tenanted: db.TenantOf(p), Owned: db.OwnedBy(p), ConversationID: src, RoundID: r2.ID, CallID: "c1", Name: "kb.search", Status: tools.StatusDone})
	s.Feedback(conversationservice.FeedbackArgs{ServiceArgs: ana, RoundID: r1.ID, Feedback: retrieval.FeedbackIgnore})
	s.Feedback(conversationservice.FeedbackArgs{ServiceArgs: ana, RoundID: r2.ID, Feedback: retrieval.FeedbackCorrect})
	s.db.Model(&conversation.Conversation{}).Where("id = ?", src).UpdateColumn("allowed_tools", `["kb.edit"]`)

	resp := s.Branch(conversationservice.BranchArgs{ServiceArgs: ana, RoundID: r2.ID, Workspace: "support"})
	b := resp.Conversation
	if resp.Common.Code != http.StatusOK || b.ID == src || b.Title != "Plans (branch)" || b.BranchOf != src || b.BranchRound != r2.ID || resp.Places.Own != "support" || b.AllowedTools != "" {
		t.Fatalf("branch: %+v", resp)
	}
	got := s.Rounds(conversationservice.RoundsArgs{ServiceArgs: ana, ConversationID: b.ID})
	if len(got.Rounds) != 2 || got.Rounds[0].Text != "one" || got.Rounds[1].Text != "two" || got.Rounds[1].Reply != r2.Reply {
		t.Fatalf("rounds: %+v", got.Rounds)
	}
	if got.Rounds[0].Feedback != "ignore" || got.Rounds[1].Feedback != "" || got.Rounds[1].ID == r2.ID || got.Rounds[1].CreatedAt.Sub(r2.CreatedAt).Abs() > time.Millisecond {
		t.Errorf("copies: %+v", got.Rounds)
	}
	if len(got.Segments) != 1 || got.Segments[0].Title != "Notes" || got.Segments[0].RoundID != got.Rounds[1].ID {
		t.Errorf("segments: %+v", got.Segments)
	}
	if len(got.ToolCalls) != 1 || got.ToolCalls[0].RoundID != got.Rounds[1].ID || got.ToolCalls[0].ConversationID != b.ID {
		t.Errorf("tool calls: %+v", got.ToolCalls)
	}

	// Continuing it sends its own history, and the source stays as it was
	chat.got = nil
	say(t, s, ana, b.ID, "another way")
	var sent []string
	for _, m := range chat.got[0].Messages {
		sent = append(sent, m.Content)
	}
	if text := strings.Join(sent, "|"); !strings.Contains(text, "two") || strings.Contains(text, "three") {
		t.Errorf("sent %q", text)
	}
	if n := len(s.Rounds(conversationservice.RoundsArgs{ServiceArgs: ana, ConversationID: src}).Rounds); n != 3 {
		t.Errorf("the source has %d rounds", n)
	}
	list := s.List(conversationservice.ListArgs{ServiceArgs: ana, Workspace: "support"})
	if len(list.Conversations) != 1 || list.Sources[src].Title != "Plans" {
		t.Errorf("listed: %+v", list)
	}

	// Later branches, of the source or of a branch, are told apart by name
	again := s.Branch(conversationservice.BranchArgs{ServiceArgs: ana, RoundID: got.Rounds[1].ID})
	if again.Conversation.Title != "Plans (branch 2)" || again.Conversation.WorkspaceID != "default" {
		t.Errorf("again: %+v", again.Conversation)
	}

	if r := s.Branch(conversationservice.BranchArgs{ServiceArgs: bo, RoundID: r2.ID}); r.Common.ErrorCode != "round_not_found" {
		t.Errorf("Bo branches Ana's: %+v", r.Common)
	}
	if r := s.Branch(conversationservice.BranchArgs{ServiceArgs: ana, RoundID: r2.ID, Workspace: "nope"}); r.Common.ErrorCode != "workspace_not_found" {
		t.Errorf("into no workspace: %+v", r.Common)
	}
	s.db.Model(&conversation.Round{}).Where("id = ?", r3.ID).UpdateColumn("status", 0)
	if r := s.Branch(conversationservice.BranchArgs{ServiceArgs: ana, RoundID: r3.ID}); r.Common.ErrorCode != "round_running" {
		t.Errorf("while it runs: %+v", r.Common)
	}
}

// A search shows what was said without its Markdown, unless that is what
// was searched for.
func TestPieceAround(t *testing.T) {
	reply := "- **Friday**: the bridge\n- **Sunday**: the *Serralves* gardens"
	if got := pieceAround(text.Plain(reply, 0), "serralves GARDENS"); got == "" || strings.Contains(got, "*") {
		t.Errorf("piece %q", got)
	}
	if got := pieceAround(reply, "**Sunday**"); !strings.HasPrefix(got, "…") || !strings.Contains(got, "**Sunday**") {
		t.Errorf("raw piece %q", got)
	}
}
