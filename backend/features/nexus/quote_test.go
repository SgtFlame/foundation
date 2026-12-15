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
	"github.com/SgtFlame/foundation/backend/features/nexus/library"
	"gorm.io/gorm"
)

// Forge 68t-1: a message or forum post quotes a passage of a space's
// library file. The passage is copied into the message, so every reader
// reads it; nexus.quote finds it again in the file for those who may open
// the file (a guest in the space included), says when it was edited or
// is gone (Changed since quoted), and warns before quoting into a channel
// whose readers may not open the file.
func TestQuotes(t *testing.T) {
	const gil = uint64(31) // a guest of tenant 1
	authz.SetGuests(func(_ context.Context, _ *gorm.DB, tenant, user uint64) (bool, error) {
		return tenant == 1 && user == gil, nil
	})
	t.Cleanup(func() { authz.SetGuests(nil) })
	s := newStack(t)
	root := kbservice.TenantRoot(s.kb, 1)
	file := "# Welcome\n\nHello.\n\n## Rules\n\nBe **kind** to each other, always.\n\nAsk before posting links.\n"
	makeVolume(t, root, "handbook", 9001, map[string]string{"guides/welcome.md": file})
	if _, err := s.pol.Grant(context.Background(), nil, authz.GrantArgs{UserID: ana, RoleID: authz.RoleViewer, Resource: "tenant:1/volume:9001"}); err != nil {
		t.Fatal(err)
	}
	s.pol.Changed()
	guest := user(gil).Principal
	guest.Guest = true
	asGuest := func(command, target string, args any) bus.Result {
		raw, _ := json.Marshal(args)
		return s.bus.Execute(bus.Request{ServiceArgs: features.ServiceArgs{Ctx: context.Background(), Principal: guest},
			ID: fmt.Sprintf("c%d", s.n.Add(1)), Type: "nexus." + command, Target: target, Args: raw})
	}
	s.ok(ana, "space.create", "lib", map[string]any{"name": "Learn"})
	s.ok(ana, "space.addMember", "lib", map[string]any{"user": fmt.Sprint(gil), "role": "writer"})
	s.ok(ana, "space.setVolumes", "lib", map[string]any{"volumes": []any{map[string]any{"id": "9001", "title": "Handbook"}}})
	s.ok(ana, "channel.create", "lib-forum", map[string]any{"name": "questions", "style": "forum", "space": "lib"})
	s.ok(ana, "channel.create", "open", map[string]any{"name": "open"})
	until(t, "Gil in the space", func() bool { return authz.HasRole(t.Context(), guest, "spaceMember", "lib") })
	until(t, "the space attaching the handbook", func() bool {
		return strings.Contains(string(s.get(ana, nexus.EntitySpace, "lib")["volumes"]), "9001")
	})
	src := library.QuoteSourceOf("lib", "9001", "guides/welcome.md")
	quote := map[string]any{"source": src, "title": "Welcome", "text": "Be kind to each other, always.", "headingPath": []string{"Welcome", "Rules"}}

	// Checked by message.post
	s.refused(ana, "message.post", "q0", map[string]any{"channel": "lib-general", "docQuote": map[string]any{"source": "https://example.com", "text": "x"}}, "must be a file of a space's library")
	s.refused(ana, "message.post", "q0", map[string]any{"channel": "lib-general", "docQuote": map[string]any{"source": src, "text": " "}}, "needs its passage")
	s.refused(ana, "message.post", "q0", map[string]any{"channel": "lib-general", "docQuote": map[string]any{"source": src, "text": strings.Repeat("a", 2001)}}, "at most 2 000 characters")

	// A guest quotes with no text of their own
	until(t, "Gil can post", func() bool {
		return asGuest("message.post", "q1", map[string]any{"channel": "lib-general", "docQuote": quote}).Common.Code < 300
	})
	m := s.get(ana, nexus.EntityMessage, "q1")
	if !strings.Contains(string(m["docQuote"]), "Be kind to each other") || !strings.Contains(string(m["docQuote"]), "nexusLibrary/lib") {
		t.Fatalf("the quote: %s", m["docQuote"])
	}
	locate := func(as features.ServiceArgs, params map[string]any) library.Located {
		t.Helper()
		raw, _ := json.Marshal(params)
		v, _, fail := s.subs.Once(as, "nexus.quote", raw)
		if fail != nil {
			t.Fatalf("nexus.quote: %v", fail.Message)
		}
		b, _ := json.Marshal(v)
		var l library.Located
		_ = json.Unmarshal(b, &l)
		return l
	}
	l := locate(features.ServiceArgs{Ctx: t.Context(), Principal: guest}, map[string]any{"message": "q1"})
	if !l.Readable || !l.Found || l.Changed || l.Line != 7 || !strings.Contains(l.Passage, "**kind**") {
		t.Fatalf("located for the guest: %+v", l)
	}

	// Forum topics and replies quote too
	s.ok(ana, "board.create", "qb", map[string]any{"channel": "lib-forum", "name": "Rules"})
	s.ok(ana, "message.post", "t1", map[string]any{"channel": "lib-forum", "board": "qb", "subject": "Kindness", "text": "See the rules", "docQuote": quote})
	s.ok(ana, "message.post", "t1r", map[string]any{"channel": "lib-forum", "parent": "t1", "docQuote": map[string]any{"source": src, "text": "Ask before posting links."}})
	until(t, "the reply's quote found", func() bool {
		l := locate(user(ana), map[string]any{"message": "t1r"})
		return l.Found && l.Line == 9
	})

	// The warning: a channel outside the space has readers who cannot open it
	if l := locate(user(ana), map[string]any{"source": src, "text": "Hello.", "channel": "open"}); l.Warn == "" || !l.Found {
		t.Fatalf("no warning for a channel outside the space: %+v", l)
	}
	if l := locate(user(ana), map[string]any{"source": src, "text": "Hello.", "channel": "lib-general"}); l.Warn != "" {
		t.Fatalf("a warning in the space's own channel: %+v", l)
	}
	// Someone outside the space reads the passage but cannot open the file
	s.ok(ana, "message.post", "q2", map[string]any{"channel": "open", "docQuote": quote})
	s.ok(bo, "channel.join", "open", map[string]any{})
	until(t, "Bo reads the passage", func() bool {
		return strings.Contains(string(s.get(bo, nexus.EntityMessage, "q2")["docQuote"]), "Be kind")
	})
	if l := locate(user(bo), map[string]any{"message": "q2"}); l.Readable || l.Found || l.Refused == "" {
		t.Fatalf("someone outside the space opened the file: %+v", l)
	}

	// Edited, it is still found; rewritten, it changed since quoted
	at := filepath.Join(root, "handbook", "guides", "welcome.md")
	if err := os.WriteFile(at, []byte(strings.Replace(file, "Be **kind** to each other, always.", "Please be kind to each other, always.", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if l := locate(user(ana), map[string]any{"message": "q1"}); !l.Found || l.Changed || l.Line != 7 {
		t.Fatalf("an edited file: %+v", l)
	}
	if err := os.WriteFile(at, []byte("# Welcome\n\nThe rules moved to the wiki.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if l := locate(user(ana), map[string]any{"message": "q1"}); l.Found || !l.Changed || !l.Readable {
		t.Fatalf("a rewritten file: %+v", l)
	}
}
