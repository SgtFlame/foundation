package impl

import (
	"context"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/ui"
	"github.com/SgtFlame/foundation/backend/features/ui/services/uiservice"
)

// Forge 68d-1: a guest opens only pages marked for guests.
func TestGuestPages(t *testing.T) {
	reg := extensions.NewRegistry()
	render := func(*ui.Render) *ui.Node { return ui.N("mui.box", "root") }
	ui.Pages.Register(reg, ui.Page{Descriptor: extensions.Descriptor{ID: "test/private"}, Title: "Private", Render: render})
	ui.Pages.Register(reg, ui.Page{Descriptor: extensions.Descriptor{ID: "test/open"}, Title: "Open", Guests: true, Render: render,
		Reach: []ui.Reach{{Action: "app.read", Resource: "app:test"}}})
	svc := New(WithRegistry(reg))
	guest := features.ServiceArgs{Ctx: context.Background(), Principal: features.Principal{Kind: features.PrincipalUser, UserID: 77, TenantID: 1, Guest: true}}
	if r := svc.Open(uiservice.OpenArgs{ServiceArgs: guest, Session: "s1", Page: "test/private"}); r.Common.ErrorCode != "not_for_guests" {
		t.Fatalf("an unmarked page: %+v", r.Common)
	}
	// its reach names an app-wide grant no guest holds (forge 68g-2)
	if r := svc.Open(uiservice.OpenArgs{ServiceArgs: guest, Session: "s2", Page: "test/open", Send: func(any) {}}); r.Common.Code >= 300 {
		t.Fatalf("a page for guests: %+v", r.Common)
	}
	member := guest
	member.Principal.Guest = false
	if r := svc.Open(uiservice.OpenArgs{ServiceArgs: member, Session: "s3", Page: "test/private", Send: func(any) {}}); r.Common.ErrorCode == "not_for_guests" {
		t.Fatalf("a member: %+v", r.Common)
	}
}
