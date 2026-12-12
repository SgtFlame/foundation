package impl

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/kb/services/collabservice"
)

// globalDoc lets in only principals of the global tenant.
type globalDoc struct{}

func (globalDoc) Key() string                               { return "global:about" }
func (globalDoc) Name() string                              { return "about" }
func (globalDoc) Load(features.ServiceArgs) (string, error) { return "", nil }
func (globalDoc) Save(features.ServiceArgs, string) error   { return nil }
func (globalDoc) Access(a features.ServiceArgs) (bool, *features.ServiceResponse) {
	if a.Principal.TenantID != features.GlobalTenantID {
		return false, a.Fail(http.StatusNotFound, log.Code("not_found").New("no such document"))
	}
	return false, nil
}

// TestGlobalDocumentJoinedFromAMember: a document opened in the global
// tenant is joined from a member's own connection as what ArgsFor gives
// for that tenant, and refused without it (forge 68f-2).
func TestGlobalDocumentJoinedFromAMember(t *testing.T) {
	s := newService(WithGracePeriod(time.Hour), WithDocumentKinds(func(string) (collabservice.DocumentKind, bool) {
		return collabservice.DocumentKind{Open: func(features.ServiceArgs, json.RawMessage) (collabservice.Document, *features.ServiceResponse) {
			return globalDoc{}, nil
		}}, true
	}))
	in2 := features.ServiceArgs{Ctx: context.Background(), Principal: features.Principal{Kind: features.PrincipalUser, UserID: 7, TenantID: features.GlobalTenantID}}
	resp := s.OpenDoc(collabservice.OpenDocArgs{ServiceArgs: in2, Kind: "global", Ref: json.RawMessage(`{}`)})
	if resp.Common.Code != 200 {
		t.Fatalf("OpenDoc: %+v", resp.Common)
	}
	own := features.ServiceArgs{Ctx: context.Background(), Principal: features.Principal{Kind: features.PrincipalUser, UserID: 7, TenantID: 1}}
	if r := s.Collaborate(collabservice.CollaborateArgs{ServiceArgs: own, FileID: resp.FileID, Conn: newFakeConn()}); r.Common.Code != http.StatusNotFound {
		t.Fatalf("joined without ArgsFor: %+v", r.Common)
	}
	a := newFakeConn()
	asked := make(chan uint64, 1)
	go s.Collaborate(collabservice.CollaborateArgs{ServiceArgs: own, FileID: resp.FileID, Conn: a, ArgsFor: func(tenant uint64) (features.ServiceArgs, *features.ServiceResponse) {
		asked <- tenant
		return in2, nil
	}})
	a.expectControl(t, "the writer's role", func(c control) bool { return c.Op == "role" && c.Writer })
	if got := <-asked; got != features.GlobalTenantID {
		t.Fatalf("ArgsFor asked for tenant %d", got)
	}
}
