package nexus_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/kb/services/kbservice"
	"github.com/SgtFlame/foundation/backend/features/live/bus"
	"github.com/SgtFlame/foundation/backend/features/nexus"
	"gorm.io/gorm"
)

func mustJSON(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

// makeVolume makes a Volume folder with its marker and files under root.
func makeVolume(t *testing.T, root, name string, id uint64, files map[string]string) {
	t.Helper()
	dir := filepath.Join(root, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".volume.json"), []byte(fmt.Sprintf(`{"id":"%d","created":"2026-12-13T00:00:00Z"}`, id)), 0o644); err != nil {
		t.Fatal(err)
	}
	for rel, text := range files {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// Forge 68s-2: a space attaches Volumes read only. Only its owner or a
// tenant administrator attaches them, and only Volumes they read
// themselves; whoever reads the space then reads them (guests included),
// through the library queries and authz (volume.read, never write), until
// they are detached or the reader leaves.
func TestSpaceLibrary(t *testing.T) {
	const gil = uint64(31) // a guest of tenant 1
	const dee = uint64(40) // a member, not in the space
	authz.SetGuests(func(_ context.Context, _ *gorm.DB, tenant, user uint64) (bool, error) {
		return tenant == 1 && user == gil, nil
	})
	t.Cleanup(func() { authz.SetGuests(nil) })
	s := newStack(t)
	root := kbservice.TenantRoot(s.kb, 1)
	makeVolume(t, root, "handbook", 9001, map[string]string{
		"guides/welcome.md": "# Welcome\n\nHello and welcome.\n\n```\n# not a heading\n```\n\n## Rules\n\nBe kind.\n",
		"guides/.hidden.md": "hidden",
		"top.md":            "Top",
		"picture.png":       "png",
	})
	makeVolume(t, root, "secret", 9002, map[string]string{"plan.md": "# Plan\n"})
	if _, err := s.pol.Grant(context.Background(), nil, authz.GrantArgs{UserID: ana, RoleID: authz.RoleViewer, Resource: "tenant:1/volume:9001"}); err != nil {
		t.Fatal(err)
	}
	s.pol.Changed()
	s.ok(ana, "space.create", "lib", map[string]any{"name": "Learn"})
	s.ok(ana, "space.addMember", "lib", map[string]any{"user": fmt.Sprint(bo), "role": "writer"})
	s.ok(ana, "space.addMember", "lib", map[string]any{"user": fmt.Sprint(cy), "role": "moderator"})
	s.ok(ana, "space.addMember", "lib", map[string]any{"user": fmt.Sprint(gil), "role": "viewer"})
	guest := user(gil)
	guest.Principal.Guest = true
	until(t, "Cy's moderator role", func() bool { return authz.HasRole(t.Context(), user(cy).Principal, "spaceModerator", "lib") })
	until(t, "Gil in the space", func() bool { return authz.HasRole(t.Context(), guest.Principal, "spaceMember", "lib") })

	reads := func(who features.ServiceArgs, volume uint64) bool {
		return authz.Check(t.Context(), who.Principal, "volume.read", fmt.Sprintf("tenant:1/volume:%d", volume)).Allowed
	}
	if reads(guest, 9001) || reads(user(bo), 9001) {
		t.Fatal("a Volume was read before the space attached it")
	}

	// Who attaches: the owner, with Volumes they read; never a moderator,
	// a writer, or a Volume they cannot read
	attach := map[string]any{"volumes": []any{map[string]any{"id": "9001", "title": "Handbook"}}}
	s.refused(bo, "space.setVolumes", "lib", attach, "only the space's owner or a tenant administrator")
	s.refused(cy, "space.setVolumes", "lib", attach, "only the space's owner or a tenant administrator")
	s.refused(ana, "space.setVolumes", "lib", map[string]any{"volumes": []any{map[string]any{"id": "9002"}}}, "you may not read Volume 9002")
	s.refused(ana, "space.setVolumes", "lib", map[string]any{"volumes": []any{map[string]any{"id": "9001"}, map[string]any{"id": "9001"}}}, "listed twice")
	makeVolume(t, kbservice.TenantRoot(s.kb, 5), "elsewhere", 9003, map[string]string{"x.md": "x"})
	s.refused(ana, "space.setVolumes", "lib", map[string]any{"volumes": []any{map[string]any{"id": "9003"}}}, "you may not read Volume 9003")
	s.ok(ana, "space.setVolumes", "lib", attach)
	until(t, "the space attaching the handbook", func() bool {
		return strings.Contains(string(s.get(ana, nexus.EntitySpace, "lib")["volumes"]), "9001")
	})

	// Readers of the space read it, guests included; never write it
	if !reads(guest, 9001) || !reads(user(bo), 9001) || !reads(user(cy), 9001) {
		t.Fatal("the space's readers do not read the attached Volume")
	}
	if reads(user(dee), 9001) || reads(guest, 9002) {
		t.Fatal("a Volume was vouched beyond the space or its Volumes")
	}
	if authz.Check(t.Context(), guest.Principal, "volume.write", "tenant:1/volume:9001").Allowed {
		t.Fatal("a space's reader may write its Volume")
	}

	lib := func(as features.ServiceArgs, params map[string]any) map[string]any {
		t.Helper()
		raw, _ := json.Marshal(params)
		v, _, fail := s.subs.Once(as, "nexus.space.library", raw)
		if fail != nil {
			t.Fatalf("library: %s", fail.Message)
		}
		b, _ := json.Marshal(v)
		var out map[string]any
		_ = json.Unmarshal(b, &out)
		return out
	}
	file := func(as features.ServiceArgs, path string) map[string]any {
		t.Helper()
		raw, _ := json.Marshal(map[string]any{"space": "lib", "volume": "9001", "path": path})
		v, _, fail := s.subs.Once(as, "nexus.space.file", raw)
		if fail != nil {
			t.Fatalf("file: %s", fail.Message)
		}
		b, _ := json.Marshal(v)
		var out map[string]any
		_ = json.Unmarshal(b, &out)
		return out
	}
	top := lib(guest, map[string]any{"space": "lib", "volume": "9001"})
	if b, _ := json.Marshal(top); !strings.Contains(string(b), `"volumes":[{"id":"9001","name":"handbook","title":"Handbook"}]`) ||
		!strings.Contains(string(b), `"folders":[{"name":"guides","path":"guides"}]`) || !strings.Contains(string(b), `"files":[{"name":"top","path":"top.md","type":"markdown"}]`) || top["refused"] != nil {
		t.Fatalf("the library's top: %s", b)
	}
	if g := lib(guest, map[string]any{"space": "lib", "volume": "9001", "path": "guides"}); len(g["files"].([]any)) != 1 {
		t.Fatalf("guides: %v", g)
	}
	for _, bad := range []map[string]any{
		{"space": "lib", "volume": "9002"},
		{"space": "lib", "volume": "9001", "path": "../secret"},
		{"space": "nowhere", "volume": "9001"},
	} {
		if lib(guest, bad)["refused"] == nil {
			t.Fatalf("%v was listed", bad)
		}
	}
	if lib(user(dee), map[string]any{"space": "lib", "volume": "9001"})["refused"] == nil {
		t.Fatal("someone outside the space listed its library")
	}
	f := file(guest, "guides/welcome.md")
	if !strings.Contains(fmt.Sprint(f["text"]), "Hello and welcome.") || len(f["outline"].([]any)) != 2 || f["name"] != "welcome" {
		t.Fatalf("the file: %v", f)
	}
	for _, bad := range []string{"guides/.hidden.md", "picture.png", "../secret/plan.md", "guides"} {
		if file(guest, bad)["refused"] == nil {
			t.Fatalf("%s was shown", bad)
		}
	}

	// A channel agent in the space reads it too
	res := s.record(ana, "record.create", "", map[string]any{"entity": nexus.EntityAgent, "values": map[string]any{"name": "Guide", "instructions": "Answer from the handbook.", "level": "fast"}})
	if res.Common.Code >= 300 {
		t.Fatalf("making the agent: %s %+v", res.Common.Message, res.Problems)
	}
	s.ok(ana, "channel.addAgent", "lib-general", map[string]any{"agent": res.Target})
	var agent uint64
	fmt.Sscan(res.Target, &agent)
	until(t, "the agent in the space's channel", func() bool { return s.agentReads(agent, "lib-general") })
	if !authz.Check(t.Context(), features.AgentPrincipal(1, agent, bo), "volume.read", "tenant:1/volume:9001").Allowed {
		t.Fatal("the space's agent does not read its Volume")
	}

	// A guest raised to moderator still attaches nothing
	s.ok(ana, "space.setRole", "lib", map[string]any{"user": fmt.Sprint(gil), "role": "moderator"})
	until(t, "Gil a moderator", func() bool { return authz.HasRole(t.Context(), guest.Principal, "spaceModerator", "lib") })
	if res := s.bus.Execute(bus.Request{ServiceArgs: guest, ID: "gil-attach", Type: "nexus.space.setVolumes", Target: "lib", Args: mustJSON(attach)}); res.Common.Code < 300 && len(res.Problems) == 0 {
		t.Fatal("a guest moderator attached a Volume")
	}

	// Leaving the space, or detaching, ends it at once
	s.ok(ana, "space.removeMember", "lib", map[string]any{"user": fmt.Sprint(bo)})
	until(t, "Bo out", func() bool { return !reads(user(bo), 9001) })
	s.ok(ana, "space.setVolumes", "lib", map[string]any{"volumes": []any{}})
	until(t, "the handbook detached", func() bool { return !reads(guest, 9001) })
	if lib(guest, map[string]any{"space": "lib", "volume": "9001"})["refused"] == nil {
		t.Fatal("a detached Volume was still listed")
	}
	if !reads(user(ana), 9001) {
		t.Fatal("the owner lost their own grant")
	}
}
