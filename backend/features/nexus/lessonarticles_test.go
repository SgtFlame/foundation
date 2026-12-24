package nexus_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/nexus"
	"github.com/SgtFlame/foundation/backend/features/nexus/spacedocs"
	"github.com/SgtFlame/foundation/backend/features/records/data"
	"github.com/SgtFlame/foundation/backend/features/text/prosemirror"
	"gorm.io/gorm"
)

// Forge 170j-7: a lesson's article written together. Its leads open its
// room and save into its working copy; readers, a member and a guest,
// are refused the room and the working copy and keep reading the published
// article until Publish changes, which keeps one version; Discard changes
// puts the published article back; a seeded lesson keeps its headings,
// lists and links through an edit of one word; a title-only edit leaves
// the article as it is.
func TestLessonArticles(t *testing.T) {
	const gil = uint64(31) // a guest of tenant 1
	authz.SetGuests(func(_ context.Context, _ *gorm.DB, tenant, user uint64) (bool, error) {
		return tenant == 1 && user == gil, nil
	})
	t.Cleanup(func() { authz.SetGuests(nil) })
	s := newStack(t)
	d := spacedocs.Deps{Records: s.data}
	// as is a person's principal, a guest's marked so
	as := func(who uint64) features.ServiceArgs {
		a := user(who)
		a.Principal.Guest = who == gil
		return a
	}
	get := func(who uint64, entity, id string) data.Record {
		s.settle()
		r, _, err := data.Get(as(who), s.data, entity, id)
		if err != nil || len(r) == 0 {
			return nil
		}
		return r
	}
	query := func(who uint64, name string, params any) map[string]any {
		t.Helper()
		raw, _ := json.Marshal(params)
		v, _, fail := s.subs.Once(as(who), "nexus."+name, raw)
		if fail != nil {
			t.Fatalf("%d's %s: %s", who, name, fail.Message)
		}
		b, _ := json.Marshal(v)
		var out map[string]any
		_ = json.Unmarshal(b, &out)
		return out
	}
	s.ok(ana, "space.create", "learn", map[string]any{"name": "Learn Axiom"})
	s.ok(ana, "space.addMember", "learn", map[string]any{"user": fmt.Sprint(bo), "role": "writer"})
	s.ok(ana, "space.addMember", "learn", map[string]any{"user": fmt.Sprint(cy), "role": "moderator"})
	s.ok(ana, "space.addMember", "learn", map[string]any{"user": fmt.Sprint(gil), "role": "writer"})
	until(t, "Cy's moderator role", func() bool { return authz.HasRole(t.Context(), user(cy).Principal, "spaceModerator", "learn") })
	s.ok(ana, "channel.create", "les", map[string]any{"name": "lessons", "style": "lessons", "space": "learn"})
	s.ok(bo, "channel.join", "les", nil)
	until(t, "Gil's channel role", func() bool { return authz.HasRole(t.Context(), as(gil).Principal, "channelGuest", "les") })
	s.ok(ana, "lessonSection.add", "s1", map[string]any{"channel": "les", "title": "Getting started"})
	md := "## Make a space\n\nPress **New space**, then:\n\n- name it\n- invite people\n\nSee [the docs](https://example.com/spaces)."
	s.ok(ana, "lesson.add", "l1", map[string]any{"channel": "les", "section": "s1", "title": "Spaces", "text": md, "body": prosemirror.FromMarkdown(md)})
	s.ok(ana, "lesson.publish", "l1", nil)

	// The room: leads write; readers are refused it
	s.settle()
	room, f := spacedocs.Open(user(cy), d, json.RawMessage(`{"lesson": "l1"}`))
	if f != nil {
		t.Fatalf("opening the lesson's room: %+v", f)
	}
	for _, who := range []uint64{ana, cy} {
		if ro, f := room.Access(user(who)); f != nil || ro {
			t.Fatalf("lead %d: read-only %v, %+v", who, ro, f)
		}
	}
	for _, who := range []uint64{bo, gil} {
		if _, f := room.Access(as(who)); f == nil || f.Code != 403 {
			t.Fatalf("reader %d let into the room: %+v", who, f)
		}
	}
	if _, f := spacedocs.Open(user(ana), d, json.RawMessage(`{"lesson": "l1", "space": "learn"}`)); f == nil {
		t.Fatal("a lesson named with a space opened")
	}
	seed, err := room.Load(user(cy))
	if err != nil || !strings.Contains(seed, `"heading"`) || !strings.Contains(seed, `"link"`) {
		t.Fatalf("the room's seed: %v %s", err, seed)
	}

	// Two leads type; each save is the working copy, which readers never see
	edit := func(who uint64, from, to string) {
		t.Helper()
		cur, err := room.Load(user(who))
		if err != nil || !strings.Contains(cur, from) {
			t.Fatalf("%d loads %s (%v), without %q", who, cur, err, from)
		}
		if err := room.Save(user(who), strings.Replace(cur, from, to, 1)); err != nil {
			t.Fatalf("%d's save: %v", who, err)
		}
	}
	edit(cy, "invite people", "invite your team")
	until(t, "Cy's working copy", func() bool {
		w := s.get(ana, nexus.EntityLessonDraft, "l1")
		return w != nil && str(w, "changed") == "true" && str(w, "by") == fmt.Sprint(cy)
	})
	edit(ana, "Press ", "First press ")
	until(t, "both edits in the working copy", func() bool {
		w := s.get(cy, nexus.EntityLessonDraft, "l1")
		return w != nil && strings.Contains(str(w, "text"), "invite your team") && strings.Contains(str(w, "text"), "First press")
	})
	if err := room.Save(user(bo), `{"format":1,"doc":{"type":"doc","content":[]}}`); err == nil {
		t.Fatal("a reader saved the working copy")
	}
	for _, who := range []uint64{bo, gil} {
		if get(who, nexus.EntityLessonDraft, "l1") != nil {
			t.Fatalf("reader %d reads the working copy", who)
		}
		if l := get(who, nexus.EntityMessage, "l1"); l == nil || strings.Contains(string(l["body"]), "invite your team") {
			t.Fatalf("reader %d sees %v", who, l)
		}
		if v := query(who, "lessonEdit", map[string]any{"lesson": "l1"}); v["lead"] != false || v["changes"] != nil {
			t.Fatalf("reader %d's lessonEdit: %v", who, v)
		}
		if l := lessonIn(query(who, "lessons", map[string]any{"channel": "les"}), "l1"); l == nil || l["changes"] == true {
			t.Fatalf("reader %d's lessons: %v", who, l)
		}
	}
	until(t, "Unpublished changes for the leads", func() bool {
		v := s.query(cy, "lessonEdit", map[string]any{"lesson": "l1"})
		l := lessonIn(s.query(ana, "lessons", map[string]any{"channel": "les"}), "l1")
		return v["lead"] == true && v["changes"] == true && l != nil && l["changes"] == true
	})

	// Publish changes: the lesson takes the working copy, one version kept
	s.refused(bo, "lesson.publishChanges", "l1", nil, "change a lesson")
	s.refused(ana, "lessonDraft.save", "l1", map[string]any{"content": map[string]any{"type": "doc"}, "channel": "les"}, "only the app")
	s.ok(cy, "lesson.publishChanges", "l1", nil)
	l := s.get(bo, nexus.EntityMessage, "l1")
	body := string(l["body"])
	if !strings.Contains(body, "invite your team") || !strings.Contains(body, "First press") || !strings.Contains(body, `"heading"`) || !strings.Contains(body, `"bulletList"`) && !strings.Contains(body, `"bullet_list"`) || !strings.Contains(body, "https://example.com/spaces") {
		t.Fatalf("the published lesson lost its formatting: %s", body)
	}
	if str(l, "versions") != "1" || s.get(bo, nexus.EntityPostVersion, "l1-v1") == nil || s.get(bo, nexus.EntityPostVersion, "l1-v2") != nil {
		t.Fatalf("versions after one publish: %s", str(l, "versions"))
	}
	if !strings.Contains(str(l, "text"), "[the docs](https://example.com/spaces)") {
		t.Fatalf("the lesson's Markdown: %q", str(l, "text"))
	}
	until(t, "no unpublished changes", func() bool {
		return s.query(cy, "lessonEdit", map[string]any{"lesson": "l1"})["changes"] == false
	})
	s.refused(cy, "lesson.publishChanges", "l1", nil, "no unpublished changes")

	// Discard changes: the published article back in the working copy
	edit(ana, "First press", "Then press")
	until(t, "a new change", func() bool { return s.query(ana, "lessonEdit", map[string]any{"lesson": "l1"})["changes"] == true })
	pub, _ := spacedocs.Published(s.get(ana, nexus.EntityMessage, "l1"))
	raw, _ := json.Marshal(map[string]any{"format": 1, "doc": pub})
	if err := room.Save(user(cy), string(raw)); err != nil { // what RestoreDoc does with no room open
		t.Fatal(err)
	}
	until(t, "discarded", func() bool {
		w := s.get(ana, nexus.EntityLessonDraft, "l1")
		return w != nil && str(w, "changed") == "false" && strings.Contains(str(w, "text"), "First press")
	})
	if cur, _ := room.Load(user(ana)); !strings.Contains(cur, "First press") || strings.Contains(cur, "Then press") {
		t.Fatalf("after discarding: %s", cur)
	}

	// A title-only edit leaves the article as it is
	before := string(s.get(ana, nexus.EntityMessage, "l1")["body"])
	s.ok(cy, "lesson.update", "l1", map[string]any{"title": "Spaces, step by step"})
	if l := s.get(ana, nexus.EntityMessage, "l1"); str(l, "subject") != "Spaces, step by step" || string(l["body"]) != before {
		t.Fatalf("a title edit changed the article: %s", l["body"])
	}

	// An article written by nexus.lesson.update (forge 77b-3) is what the
	// room opens next, not the older working copy
	const newer = "## Make a space\n\nFirst press New space. Written from a file."
	s.ok(cy, "lesson.update", "l1", map[string]any{"text": newer, "body": prosemirror.FromMarkdown(newer)})
	s.settle()
	if cur, _ := room.Load(user(ana)); !strings.Contains(cur, "Written from a file") {
		t.Fatalf("the room brings the old article back: %s", cur)
	}
	edit(ana, "Written from a file", "Written together")
	until(t, "the working copy leads again", func() bool {
		cur, _ := room.Load(user(cy))
		return strings.Contains(cur, "Written together")
	})

	// An unpublished lesson's Publish publishes its working copy
	s.ok(cy, "lesson.add", "l2", map[string]any{"channel": "les", "section": "s1", "title": "Channels"})
	s.settle()
	r2, f := spacedocs.Open(user(cy), d, json.RawMessage(`{"lesson": "l2"}`))
	if f != nil {
		t.Fatal(f)
	}
	if cur, err := r2.Load(user(cy)); err != nil || cur != "" {
		t.Fatalf("a new lesson's room: %q %v", cur, err)
	}
	if err := r2.Save(user(cy), `{"format":1,"doc":{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"A channel is a room."}]}]}}`); err != nil {
		t.Fatal(err)
	}
	until(t, "l2's working copy", func() bool { return s.get(cy, nexus.EntityLessonDraft, "l2") != nil })
	s.ok(cy, "lesson.publish", "l2", nil)
	if l := s.get(bo, nexus.EntityMessage, "l2"); l == nil || !strings.Contains(str(l, "text"), "A channel is a room.") || str(l, "versions") == "1" {
		t.Fatalf("l2 published: %v", l)
	}
}
