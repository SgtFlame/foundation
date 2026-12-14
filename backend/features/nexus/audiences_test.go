package nexus_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/nexus"
)

// Forge 68a-2: audiences. A space's owner lets everyone holding a tenant
// role, or every member of the tenant, into the space with a role, a
// private space too; a person's role is the higher of their own and their
// audiences', worked out at each request, and the hourly sweep keeps the
// memberships audiences gave in step.
func TestSpaceAudiences(t *testing.T) {
	s := newStack(t)
	ctx := context.Background()
	editor := fmt.Sprint("role:", authz.RoleEditor)
	if _, err := s.pol.Grant(ctx, nil, authz.GrantArgs{UserID: bo, RoleID: authz.RoleEditor, Resource: "tenant:1"}); err != nil {
		t.Fatal(err)
	}
	s.ok(ana, "space.create", "ps", map[string]any{"name": "Support", "private": true})
	if s.get(bo, nexus.EntitySpace, "ps") != nil {
		t.Fatal("Bo sees a private space no audience opens")
	}

	// Only the owner sets audiences, and only well-formed ones
	s.refused(bo, "space.setAudiences", "ps", map[string]any{"audiences": []any{}}, "there is no space")
	s.refused(ana, "space.setAudiences", "ps", map[string]any{"audiences": []any{map[string]any{"who": "everyone", "role": "writer"}}}, "who is members or role:<id>")
	s.refused(ana, "space.setAudiences", "ps", map[string]any{"audiences": []any{map[string]any{"who": "members", "role": "owner"}}}, "viewer, writer or moderator")
	s.refused(ana, "space.setAudiences", "ps", map[string]any{"audiences": []any{map[string]any{"who": "members", "role": "viewer"}, map[string]any{"who": "members", "role": "writer"}}}, "each audience once")
	s.ok(ana, "space.setAudiences", "ps", map[string]any{"audiences": []any{map[string]any{"who": editor, "role": "viewer"}}})

	// Bo, an Editor, sees and joins it as a viewer; Cy, who holds no role, does not
	until(t, "Bo sees the space", func() bool { return s.get(bo, nexus.EntitySpace, "ps") != nil })
	if s.get(cy, nexus.EntitySpace, "ps") != nil {
		t.Fatal("Cy sees the space")
	}
	s.refused(cy, "space.join", "ps", map[string]any{}, "there is no space")
	s.ok(bo, "space.join", "ps", map[string]any{})
	m := s.get(ana, nexus.EntitySpaceMember, fmt.Sprint("ps-", bo))
	if str(m, "role") != "viewer" || str(m, "via") != "audience" {
		t.Fatalf("Bo's membership: %s", m)
	}
	until(t, "Bo in general", func() bool { return s.get(bo, nexus.EntityChannel, "ps-general") != nil })
	s.refused(bo, "message.post", "m-bo-1", map[string]any{"channel": "ps-general", "text": "hi"}, "only the space's writers start messages")

	// Every member of the tenant writes: the higher role counts at once
	s.ok(ana, "space.setAudiences", "ps", map[string]any{"audiences": []any{map[string]any{"who": editor, "role": "viewer"}, map[string]any{"who": "members", "role": "writer"}}})
	s.ok(bo, "message.post", "m-bo-2", map[string]any{"channel": "ps-general", "text": "now I can"})
	until(t, "Cy sees the space", func() bool { return s.get(cy, nexus.EntitySpace, "ps") != nil })
	s.ok(cy, "space.join", "ps", map[string]any{})
	until(t, "Cy in general", func() bool { return s.get(cy, nexus.EntityChannel, "ps-general") != nil })
	s.ok(cy, "message.post", "m-cy-1", map[string]any{"channel": "ps-general", "text": "hello"})

	// Editors moderate: Bo adds people without being added himself
	s.ok(ana, "space.setAudiences", "ps", map[string]any{"audiences": []any{map[string]any{"who": editor, "role": "moderator"}, map[string]any{"who": "members", "role": "writer"}}})
	s.ok(bo, "space.addMember", "ps", map[string]any{"user": fmt.Sprint(dee), "role": "viewer"})
	s.refused(bo, "space.setAudiences", "ps", map[string]any{"audiences": []any{}}, "only the space's owner sets its audiences")

	// The sweep gives Bo the moderator role his audience gives now
	s.tick("onAudienceSweep")
	for i := 0; str(s.get(ana, nexus.EntitySpaceMember, fmt.Sprint("ps-", bo)), "role") != "moderator"; i++ {
		if i > 100 {
			t.Fatalf("Bo's role did not follow: %s\njobs:\n%s", s.get(ana, nexus.EntitySpaceMember, fmt.Sprint("ps-", bo)), s.jobLines())
		}
		time.Sleep(50 * time.Millisecond)
	}

	if str(s.get(ana, nexus.EntitySpaceMember, fmt.Sprint("ps-", bo)), "via") != "audience" {
		t.Fatal("the sweep's change is still an audience's")
	}

	// Without audiences, the sweep takes out those they let in; a role set
	// by hand stays
	s.ok(ana, "space.setRole", "ps", map[string]any{"user": fmt.Sprint(cy), "role": "writer"})
	if str(s.get(ana, nexus.EntitySpaceMember, fmt.Sprint("ps-", cy)), "via") != "" {
		t.Fatal("a role set by hand is still an audience's")
	}
	s.ok(ana, "space.setAudiences", "ps", map[string]any{"audiences": []any{}})
	s.tick("onAudienceSweep")
	until(t, "Bo is out", func() bool { return s.get(ana, nexus.EntitySpaceMember, fmt.Sprint("ps-", bo)) == nil })
	for i := 0; s.get(ana, nexus.EntityMember, fmt.Sprint("ps-general-", bo)) != nil; i++ {
		if i > 100 {
			t.Fatalf("Bo still in general %s\n%s\n%s", s.jobLines(), s.get(ana, nexus.EntityChannel, "ps-general"), s.get(ana, nexus.EntityMember, fmt.Sprint("ps-general-", bo)))
		}
		time.Sleep(50 * time.Millisecond)
	}
	until(t, "Bo no longer sees general", func() bool { return s.get(bo, nexus.EntityChannel, "ps-general") == nil })
	if s.get(ana, nexus.EntitySpaceMember, fmt.Sprint("ps-", cy)) == nil {
		t.Fatal("the sweep removed Cy, whose role was set by hand")
	}
}
