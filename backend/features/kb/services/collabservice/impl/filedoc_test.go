package impl

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/kb/services/collabservice"
	"github.com/SgtFlame/foundation/backend/features/kb/services/kbservice"
	"github.com/SgtFlame/foundation/backend/features/kb/services/volumeservice"
)

// pageLike is a FileDocument that lets in user 7 only (a docs page shared
// with them), read-only.
type pageLike struct{ file string }

func (p pageLike) Key() string                               { return "page:1" }
func (p pageLike) Name() string                              { return "page 1" }
func (p pageLike) File() string                              { return p.file }
func (p pageLike) FileType() string                          { return "document" }
func (p pageLike) Load(features.ServiceArgs) (string, error) { return "", nil }
func (p pageLike) Save(features.ServiceArgs, string) error   { return nil }
func (p pageLike) Access(args features.ServiceArgs) (bool, *features.ServiceResponse) {
	if args.Principal.UserID == 7 {
		return true, nil
	}
	return false, args.Fail(http.StatusForbidden, log.Code("forbidden").Errorf("not shared with you"))
}

// A file opened as a page and as a file is one room, which lets in whom
// either way lets in (forge 35a-3).
func TestFileDocumentSharesTheFileRoom(t *testing.T) {
	root := t.TempDir()
	volume := filepath.Join(root, "vol")
	file := filepath.Join(volume, "page.doc.json")
	_ = os.MkdirAll(volume, 0o755)
	_ = os.WriteFile(filepath.Join(volume, volumeservice.MarkerFile), []byte("{}"), 0o644)
	_ = os.WriteFile(file, []byte(`{"format":1,"doc":{"type":"doc","content":[]}}`), 0o644)
	kinds := func(kind string) (collabservice.DocumentKind, bool) {
		return collabservice.DocumentKind{Open: func(args features.ServiceArgs, _ json.RawMessage) (collabservice.Document, *features.ServiceResponse) {
			return pageLike{file: file}, nil
		}}, kind == "page"
	}
	s := newService(WithRoot(root), WithGracePeriod(time.Hour), WithFileEvents(volumeservice.NewFileEvents()), WithDocumentKinds(kinds))
	guest := features.ServiceArgs{Ctx: context.Background(), Principal: features.Principal{Kind: features.PrincipalUser, UserID: 7, TenantID: features.LocalTenantID}}
	byPage := s.OpenDoc(collabservice.OpenDocArgs{ServiceArgs: guest, Kind: "page", Ref: json.RawMessage(`{}`)})
	if byPage.Common.Code != 200 || !byPage.ReadOnly {
		t.Fatalf("OpenDoc: %+v read-only %v", byPage.Common, byPage.ReadOnly)
	}
	local := features.ServiceArgs{Ctx: context.Background(), Principal: features.LocalPrincipal()}
	byFile := s.OpenFile(collabservice.OpenFileArgs{ServiceArgs: local, Path: *kbservice.NewVolumePath().Folder("vol", "page"), Type: "document"})
	if byFile.Common.Code != 200 || byFile.FileID != byPage.FileID {
		t.Fatalf("OpenFile gave room %d, the page's is %d (%+v)", byFile.FileID, byPage.FileID, byFile.Common)
	}
	// (no policy is installed here, so the Volume lets in every user;
	// docs/app's TestPageRoom checks the page's own rule)
	r := s.room(byPage.FileID)
	if _, failed := r.check(features.ServiceArgs{Ctx: context.Background(), Principal: features.AnonymousPrincipal()}); failed == nil {
		t.Errorf("an anonymous caller was let in")
	}
	if ro, failed := r.check(local); failed != nil || ro {
		t.Errorf("a Volume writer: read-only %v, %+v", ro, failed)
	}
	// opened again as a page, the room does not add the page's access twice
	_ = s.OpenDoc(collabservice.OpenDocArgs{ServiceArgs: guest, Kind: "page", Ref: json.RawMessage(`{}`)})
	if n := len(r.access); n != 2 {
		t.Errorf("the room has %d ways in, want 2", n)
	}
}
