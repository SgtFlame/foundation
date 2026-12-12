package nexus_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/kb/services/collabservice"
	"github.com/SgtFlame/foundation/backend/features/nexus"
	"github.com/SgtFlame/foundation/backend/features/nexus/spacedocs"
)

// Forge 68r-1: a space's and a channel's document. New spaces start with
// one; its room lets in whoever reads the space and writes for its owner
// and moderators; saves are the app's, keeping when and by whom; readers
// see Updated until they mark it seen; a forum has a blurb instead; a
// channel agent is given both documents.
func TestSpaceDocuments(t *testing.T) {
	s := newStack(t)
	d := spacedocs.Deps{Records: s.data}
	open := func(as uint64, ref string) (collabservice.Document, *features.ServiceResponse) {
		return spacedocs.Open(user(as), d, json.RawMessage(ref))
	}
	s.ok(ana, "space.create", "hub", map[string]any{"name": "Hub"})
	s.ok(ana, "space.addMember", "hub", map[string]any{"user": fmt.Sprint(bo), "role": "writer"})
	s.ok(ana, "space.addMember", "hub", map[string]any{"user": fmt.Sprint(cy), "role": "moderator"})
	until(t, "Cy's moderator role", func() bool { return authz.HasRole(t.Context(), user(cy).Principal, "spaceModerator", "hub") })
	sp := s.get(ana, nexus.EntitySpace, "hub")
	if !strings.Contains(str(sp, "docText"), "How to get help") || len(sp["doc"]) < 10 {
		t.Fatalf("the space's starter document: %s / %s", sp["doc"], str(sp, "docText"))
	}

	// The room: the owner and a moderator write, a writer only reads
	doc, f := open(ana, `{"space": "hub"}`)
	if f != nil {
		t.Fatalf("opening the space's document: %+v", f)
	}
	for _, c := range []struct {
		who      uint64
		readOnly bool
	}{{ana, false}, {cy, false}, {bo, true}} {
		ro, f := doc.Access(user(c.who))
		if f != nil || ro != c.readOnly {
			t.Fatalf("user %d: read-only %v (%+v), not %v", c.who, ro, f, c.readOnly)
		}
	}
	if loaded, err := doc.Load(user(bo)); err != nil || !strings.Contains(loaded, `"format":1`) {
		t.Fatalf("the room's seed: %q %v", loaded, err)
	}
	if _, f := open(ana, `{"space": "hub", "channel": "hub-general"}`); f == nil {
		t.Fatal("a document named both ways opened")
	}
	if _, f := open(ana, `{"space": "nowhere"}`); f == nil || f.ErrorCode != "no_document" {
		t.Fatalf("a missing space: %+v", f)
	}
	rules := `{"format":1,"doc":{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"No spam. Be kind."}]}]}}`
	if err := doc.Save(user(bo), rules); err == nil {
		t.Fatal("a writer saved the space's document")
	}
	before := s.query(bo, "doc", map[string]any{"space": "hub"})
	if before["found"] != true || before["title"] != "About Hub" || before["updated"] != false {
		t.Fatalf("the document before a change: %v", before)
	}
	if err := doc.Save(user(cy), rules); err != nil {
		t.Fatalf("the moderator's save: %v", err)
	}
	sp = s.get(ana, nexus.EntitySpace, "hub")
	if str(sp, "docText") != "No spam. Be kind." || str(sp, "docBy") != fmt.Sprint(cy) || str(sp, "docAt") == "" {
		t.Fatalf("after the save: text %q by %q at %q", str(sp, "docText"), str(sp, "docBy"), str(sp, "docAt"))
	}
	s.refused(ana, "space.saveDoc", "hub", map[string]any{"content": map[string]any{"type": "doc"}}, "only the app saves")

	// Updated until each reader marks it seen
	until(t, "Bo sees Updated", func() bool { return s.query(bo, "doc", map[string]any{"space": "hub"})["updated"] == true })
	s.ok(bo, "space.docSeen", "hub", nil)
	s.ok(bo, "space.docSeen", "hub", nil) // again: nothing changes
	until(t, "Bo's Updated cleared", func() bool { return s.query(bo, "doc", map[string]any{"space": "hub"})["updated"] == false })
	if s.query(ana, "doc", map[string]any{"space": "hub"})["updated"] != true {
		t.Fatal("Ana's Updated was cleared by Bo")
	}
	if s.get(ana, nexus.EntityDocSeen, "s-hub-8") != nil {
		t.Fatal("Ana reads Bo's seen mark")
	}

	// The title: the owner and moderators set it
	s.refused(bo, "space.setDoc", "hub", map[string]any{"title": "Mine"}, "only the space's owner and moderators")
	s.ok(cy, "space.setDoc", "hub", map[string]any{"title": "House rules"})
	until(t, "the new title", func() bool { return s.query(bo, "doc", map[string]any{"space": "hub"})["title"] == "House rules" })

	// A forum takes a blurb, not a document
	s.ok(ana, "channel.create", "hub-help", map[string]any{"name": "help", "style": "forum", "space": "hub"})
	until(t, "the forum", func() bool { return s.get(ana, nexus.EntityChannel, "hub-help") != nil })
	if _, f := open(ana, `{"channel": "hub-help"}`); f == nil || f.ErrorCode != "forum_blurb" {
		t.Fatalf("a forum's document opened: %+v", f)
	}
	s.refused(ana, "channel.setDoc", "hub-help", map[string]any{"title": "About"}, "a forum has a blurb")
	s.refused(ana, "channel.setDoc", "hub-help", map[string]any{"blurb": strings.Repeat("x", 501)}, "at most 500")
	s.refused(ana, "channel.setDoc", "hub-general", map[string]any{"blurb": "hi"}, "only a forum has a blurb")
	s.ok(cy, "channel.setDoc", "hub-help", map[string]any{"blurb": "Ask **one** question per topic."})
	until(t, "the forum's blurb", func() bool {
		q := s.query(bo, "doc", map[string]any{"channel": "hub-help"})
		return q["blurb"] == "Ask **one** question per topic." && q["forum"] == true && q["updated"] == true
	})

	// A channel's document, given to its agent with the space's
	gen, f := open(cy, `{"channel": "hub-general"}`)
	if f != nil {
		t.Fatalf("opening general's document: %+v", f)
	}
	if ro, _ := gen.Access(user(cy)); ro {
		t.Fatal("the space's moderator cannot write a channel's document")
	}
	if err := gen.Save(user(cy), `{"format":1,"doc":{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"General is for planning the week."}]}]}}`); err != nil {
		t.Fatal(err)
	}
	res := s.record(ana, "record.create", "", map[string]any{"entity": nexus.EntityAgent, "values": map[string]any{"name": "Helper", "instructions": "Help out.", "level": "fast"}})
	if res.Common.Code >= 300 {
		t.Fatalf("making the agent: %s %+v", res.Common.Message, res.Problems)
	}
	s.ok(ana, "channel.addAgent", "hub-general", map[string]any{"agent": res.Target})
	var agent uint64
	fmt.Sscan(res.Target, &agent)
	until(t, "the agent in general", func() bool { return s.agentReads(agent, "hub-general") })
	s.model.say("Sure.")
	s.ok(bo, "message.post", "m-doc-1", map[string]any{"channel": "hub-general", "text": "@Helper what is this for?", "mentions": []string{res.Target}})
	until(t, "the agent's prompt", func() bool { return len(s.model.seen()) > 0 })
	p := s.model.seen()[0]
	if !strings.Contains(p, "No spam. Be kind.") || !strings.Contains(p, "General is for planning the week.") {
		t.Fatalf("the agent's prompt lacks the documents: %s", p)
	}
}
