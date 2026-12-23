package nexus_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/nexus"
)

// Forge 68f-2: the support and training templates, audiences given up
// front, and a support space's triage channel kept to its moderators.
func TestSupportAndTrainingSpaces(t *testing.T) {
	s := newStack(t)
	s.refused(ana, "space.create", "bad", map[string]any{"name": "Bad", "template": "support", "audiences": []any{map[string]any{"who": "everyone", "role": "viewer"}}}, "an audience is {who, role}")
	s.ok(ana, "space.create", "sup", map[string]any{"name": "Support", "template": "support",
		"audiences": []any{map[string]any{"who": "members", "role": "viewer"}}})
	s.ok(ana, "space.create", "trn", map[string]any{"name": "Training", "template": "training"})

	sp := s.get(ana, nexus.EntitySpace, "sup")
	if str(sp, "audiences") != "[map[role:viewer who:members]]" {
		t.Fatalf("the support space's audiences: %v", sp["audiences"])
	}
	for id, style := range map[string]string{"sup-questions": "forum", "sup-announcements": "posts", "sup-triage": "chat", "trn-announcements": "posts", "trn-lessons": "posts", "trn-questions": "forum"} {
		c := s.get(ana, nexus.EntityChannel, id)
		if c == nil || str(c, "style") != style {
			t.Fatalf("channel %s: %v", id, c)
		}
	}
	tri := s.get(ana, nexus.EntityChannel, "sup-triage")
	if str(tri, "private") != "true" || str(tri, "moderators") != "true" {
		t.Fatalf("triage: %v", tri)
	}
	if str(s.get(ana, nexus.EntityChannel, "trn-lessons"), "announcements") != "true" {
		t.Fatal("lessons are posted by the trainers only")
	}
	if s.get(ana, nexus.EntityMember, "sup-triage-"+fmt.Sprint(ana)) == nil {
		t.Fatal("the owner is not in triage")
	}

	// A moderator joins triage; a writer leaves it
	s.ok(ana, "space.addMember", "sup", map[string]any{"user": fmt.Sprint(cy), "role": "moderator"})
	s.ok(ana, "space.addMember", "sup", map[string]any{"user": fmt.Sprint(bo), "role": "writer"})
	until(t, "Cy in triage", func() bool {
		return s.get(ana, nexus.EntityMember, fmt.Sprintf("sup-triage-%d", cy)) != nil && authz.HasRole(t.Context(), user(cy).Principal, "member", "sup-triage")
	})
	if s.get(ana, nexus.EntityMember, fmt.Sprintf("sup-triage-%d", bo)) != nil {
		t.Fatal("a writer was put in triage")
	}
	s.ok(ana, "space.setRole", "sup", map[string]any{"user": fmt.Sprint(bo), "role": "moderator"})
	until(t, "Bo raised into triage", func() bool { return s.get(ana, nexus.EntityMember, fmt.Sprintf("sup-triage-%d", bo)) != nil })
	s.ok(ana, "space.setRole", "sup", map[string]any{"user": fmt.Sprint(cy), "role": "writer"})
	until(t, "Cy out of triage", func() bool {
		return s.get(ana, nexus.EntityMember, fmt.Sprintf("sup-triage-%d", cy)) == nil && !authz.HasRole(t.Context(), user(cy).Principal, "member", "sup-triage")
	})
	s.ok(ana, "space.removeMember", "sup", map[string]any{"user": fmt.Sprint(bo)})
	until(t, "Bo gone from triage", func() bool { return s.get(ana, nexus.EntityMember, fmt.Sprintf("sup-triage-%d", bo)) == nil })
}

// Forge 68f-2: New space reads the tenant's roles from nexus.access
// without a space.
func TestAccessWithoutASpace(t *testing.T) {
	s := newStack(t)
	until(t, "the roles", func() bool {
		a := s.query(ana, "access", map[string]any{})
		return a["found"] == false && fmt.Sprint(a["members"]) == "3" && a["roles"] != nil
	})
}

// Forge 68f-2: a channel without a document shows its space's with orSpace.
func TestChannelShowsItsSpacesDocument(t *testing.T) {
	s := newStack(t)
	s.ok(ana, "space.create", "sd", map[string]any{"name": "Docs", "template": "support"})
	until(t, "the fallback", func() bool {
		d := s.query(ana, "doc", map[string]any{"channel": "sd-announcements", "orSpace": true})
		return d["kind"] == "space" && d["id"] == "sd" && d["empty"] == false
	})
	if d := s.query(ana, "doc", map[string]any{"channel": "sd-announcements"}); d["kind"] != "channel" || d["empty"] != true {
		t.Fatalf("without orSpace: %v", d)
	}
	if d := s.query(ana, "doc", map[string]any{"channel": "sd-questions", "orSpace": true}); d["kind"] != "channel" || d["forum"] != true {
		t.Fatalf("a forum keeps its blurb: %v", d)
	}
}

// Forge 170j-5: the academy template makes a lessons channel, a questions
// forum and a webinars channel, under a welcome document of its own.
func TestAcademySpace(t *testing.T) {
	s := newStack(t)
	s.ok(ana, "space.create", "acd", map[string]any{"name": "Learn", "template": "academy"})
	for id, style := range map[string]string{"acd-lessons": "lessons", "acd-questions": "forum", "acd-webinars": "posts"} {
		c := s.get(ana, nexus.EntityChannel, id)
		if c == nil || str(c, "style") != style {
			t.Fatalf("channel %s: %v", id, c)
		}
	}
	if str(s.get(ana, nexus.EntityChannel, "acd-webinars"), "announcements") != "true" {
		t.Fatal("webinars are posted by the moderators only")
	}
	if sp := s.get(ana, nexus.EntitySpace, "acd"); !strings.Contains(str(sp, "docText"), "Start with the first lesson") {
		t.Fatalf("the academy's document: %v", sp["docText"])
	}
	// a lesson goes straight into its lessons channel
	until(t, "Ana moderates the academy", func() bool {
		return authz.HasRole(t.Context(), user(ana).Principal, "spaceModerator", "acd")
	})
	s.ok(ana, "lessonSection.add", "acd-s1", map[string]any{"channel": "acd-lessons", "title": "Start here"})
	s.ok(ana, "lesson.add", "acd-l1", map[string]any{"channel": "acd-lessons", "section": "acd-s1", "title": "Create a lesson"})
	// an unknown template is still refused
	s.refused(ana, "space.create", "bad", map[string]any{"name": "Bad", "template": "nope"}, "there is no template nope")
}
