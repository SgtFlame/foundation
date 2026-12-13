package impl

import (
	"context"
	"encoding/json"
	"github.com/SgtFlame/foundation/backend/features/kb/services/kbservice"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/kb/services/collabservice"
	"github.com/SgtFlame/foundation/backend/features/kb/services/volumeservice"
	"github.com/SgtFlame/foundation/backend/features/text/prosemirror"
)

// Suggestions go into the file while nobody has it open, keeping what the
// file holds beside its doc, and to the writer once someone does; a
// Commenter may suggest, a Guest may not (forge 35b-5).
func TestSuggestDoc(t *testing.T) {
	base := t.TempDir()
	root := kbservice.TenantRoot(base, 1)
	_ = os.MkdirAll(root, 0o755)
	volume := filepath.Join(root, "vol")
	file := filepath.Join(volume, "page.doc.json")
	_ = os.MkdirAll(volume, 0o755)
	_ = os.WriteFile(filepath.Join(volume, volumeservice.MarkerFile), []byte("{}"), 0o644)
	_ = os.WriteFile(file, []byte(`{"format":1,"page":{"size":"a4"},"doc":{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Rooms hold four."}]}]}}`), 0o644)
	kinds := func(kind string) (collabservice.DocumentKind, bool) {
		return collabservice.DocumentKind{Open: func(features.ServiceArgs, json.RawMessage) (collabservice.Document, *features.ServiceResponse) {
			return suggester{pageLike{file: file}}, nil
		}}, kind == "page"
	}
	events := volumeservice.NewFileEvents()
	saved := 0
	events.Subscribe(func(volumeservice.FileEvent) { saved++ })
	s := newService(WithRoot(base), WithGracePeriod(time.Hour), WithFileEvents(events), WithDocumentKinds(kinds))
	as := func(user uint64) features.ServiceArgs {
		return features.ServiceArgs{Ctx: context.Background(), Principal: features.Principal{Kind: features.PrincipalUser, UserID: user, TenantID: features.LocalTenantID}}
	}
	by := prosemirror.SuggestedBy{Author: "7", Name: "Cam", Time: 5, ID: "r1"}
	suggest := func(user uint64, edits ...prosemirror.SuggestEdit) collabservice.SuggestDocResponse {
		return s.SuggestDoc(collabservice.SuggestDocArgs{ServiceArgs: as(user), Kind: "page", Ref: json.RawMessage(`{}`), Edits: edits, By: by})
	}

	if resp := suggest(7, prosemirror.SuggestEdit{Find: "four", Replace: "six"}); resp.Common.Code != 200 || resp.Live {
		t.Fatalf("SuggestDoc = %+v", resp.Common)
	}
	raw, _ := os.ReadFile(file)
	if !strings.Contains(string(raw), `"page":{"size":"a4"}`) || !strings.Contains(string(raw), `"deletion"`) || saved != 1 {
		t.Fatalf("file %s, %d saves", raw, saved)
	}
	doc, _ := prosemirror.Parse(raw)
	if got := prosemirror.PlainText(doc); got != "Rooms hold four." {
		t.Errorf("plain text %q", got)
	}
	// All or none; someone the page is not shared with is refused
	if resp := suggest(7, prosemirror.SuggestEdit{Find: "Rooms", Replace: "Halls"}, prosemirror.SuggestEdit{Find: "lunch"}); resp.Common.Code != http.StatusConflict {
		t.Fatalf("a missing find gave %+v", resp.Common)
	}
	if resp := suggest(8, prosemirror.SuggestEdit{Find: "Rooms", Replace: "Halls"}); resp.Common.Code != http.StatusForbidden {
		t.Fatalf("a stranger gave %+v", resp.Common)
	}

	// Open: the writer, a Commenter here, is sent them
	id := s.OpenDoc(collabservice.OpenDocArgs{ServiceArgs: as(7), Kind: "page", Ref: json.RawMessage(`{}`)}).FileID
	conn := newFakeConn()
	go s.Collaborate(collabservice.CollaborateArgs{ServiceArgs: as(7), FileID: id, Conn: conn})
	conn.expectControl(t, "writer role", func(c control) bool { return c.Op == "role" && c.Writer })
	conn.in <- controlMessage(control{Op: "seeded"})
	conn.expectControl(t, "ready", func(c control) bool { return c.Op == "ready" })
	answered := make(chan collabservice.SuggestDocResponse, 1)
	go func() {
		answered <- suggest(7, prosemirror.SuggestEdit{After: "Rooms", Blocks: prosemirror.SuggestedBlocks("A new line.", by)})
	}()
	var asked control
	conn.expectControl(t, "edit", func(c control) bool { asked = c; return c.Op == "edit" })
	if len(asked.Suggestions) != 1 || asked.By == nil || asked.By.ID != "r1" || len(asked.Suggestions[0].Blocks) != 1 {
		t.Fatalf("edit sent = %+v", asked)
	}
	conn.in <- controlMessage(control{Op: "edited", ID: asked.ID, Code: 200})
	if resp := <-answered; resp.Common.Code != 200 || !resp.Live {
		t.Fatalf("live SuggestDoc = %+v", resp.Common)
	}
}

// A direct call on a file nobody has open applies its own changes plainly
// (forge 62m-2a, a page keeper in edit mode); a Commenter's stays a
// suggestion, and once the file is open every call is one.
func TestSuggestDocDirect(t *testing.T) {
	base := t.TempDir()
	root := kbservice.TenantRoot(base, 1)
	_ = os.MkdirAll(root, 0o755)
	volume := filepath.Join(root, "vol")
	file := filepath.Join(volume, "page.doc.json")
	_ = os.MkdirAll(volume, 0o755)
	_ = os.WriteFile(filepath.Join(volume, volumeservice.MarkerFile), []byte("{}"), 0o644)
	_ = os.WriteFile(file, []byte(`{"format":1,"doc":{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Rooms hold four."}]}]}}`), 0o644)
	readOnly := false
	kinds := func(kind string) (collabservice.DocumentKind, bool) {
		return collabservice.DocumentKind{Open: func(features.ServiceArgs, json.RawMessage) (collabservice.Document, *features.ServiceResponse) {
			if readOnly {
				return suggester{pageLike{file: file}}, nil
			}
			return writable{pageLike{file: file}}, nil
		}}, kind == "page"
	}
	s := newService(WithRoot(base), WithGracePeriod(time.Hour), WithFileEvents(volumeservice.NewFileEvents()), WithDocumentKinds(kinds))
	as := features.ServiceArgs{Ctx: context.Background(), Principal: features.Principal{Kind: features.PrincipalUser, UserID: 7, TenantID: features.LocalTenantID}}
	by := prosemirror.SuggestedBy{Author: "7", Name: "Keeper", Time: 5, ID: "k1"}
	call := func(find, replace string) collabservice.SuggestDocResponse {
		return s.SuggestDoc(collabservice.SuggestDocArgs{ServiceArgs: as, Kind: "page", Ref: json.RawMessage(`{}`), Edits: []prosemirror.SuggestEdit{{Find: find, Replace: replace}}, By: by, Direct: true})
	}

	resp := call("four", "six")
	if resp.Common.Code != 200 || !resp.Direct {
		t.Fatalf("direct SuggestDoc = %+v direct=%v", resp.Common, resp.Direct)
	}
	raw, _ := os.ReadFile(file)
	if strings.Contains(string(raw), `"deletion"`) || strings.Contains(string(raw), `"insertion"`) {
		t.Fatalf("direct edit left marks: %s", raw)
	}
	doc, _ := prosemirror.Parse(raw)
	if got := prosemirror.PlainText(doc); got != "Rooms hold six." {
		t.Fatalf("plain text %q", got)
	}

	readOnly = true
	if resp := call("six", "eight"); resp.Common.Code != 200 || resp.Direct {
		t.Fatalf("a Commenter's direct call = %+v direct=%v", resp.Common, resp.Direct)
	}
	raw, _ = os.ReadFile(file)
	if !strings.Contains(string(raw), `"deletion"`) {
		t.Fatalf("a Commenter's call was applied: %s", raw)
	}
}

// writable is pageLike that user 7 may change (a Member).
type writable struct{ pageLike }

func (w writable) Access(args features.ServiceArgs) (bool, *features.ServiceResponse) {
	_, failed := w.pageLike.Access(args)
	return false, failed
}
