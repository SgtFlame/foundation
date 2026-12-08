package forms_test

import (
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/forms"
)

// The Form view's query (forge 45c): a published form for any signed-in
// member, without hidden fields and with each input's records field; its
// draft for its editors; a guest refused an internal form; an unpublished
// form shown as a problem; and a new record of a type, its fields or the
// ones named.
func TestFill(t *testing.T) {
	f := setup(t)
	form, ids := f.contactForm()
	v := forms.Fill(args(), *f.deps, forms.FillParams{Form: form})
	if v.Problem != "" || v.Mode != "form" || v.Title != "Get in touch" || v.Entity != "contact" || len(v.Fields) != 3 {
		t.Fatalf("view %+v", v)
	}
	if v.Fields[0].ID != ids["email"] || v.Fields[0].Editor == nil || v.Fields[0].Editor.Type != "text" || v.Fields[0].Editor.Name != "Email" || !v.Fields[0].Editor.Required {
		t.Fatalf("email %+v", v.Fields[0])
	}
	for _, x := range v.Fields {
		if x.ID == ids["source"] {
			t.Fatal("a hidden field is drawn")
		}
	}
	// a member with no grant on the forms app's records still sees it
	member := features.ServiceArgs{Ctx: args().Ctx, Principal: features.Principal{Kind: features.PrincipalUser, UserID: 42, TenantID: features.LocalTenantID}}
	if m := forms.Fill(member, *f.deps, forms.FillParams{Form: form}); m.Problem != "" || len(m.Fields) != 3 {
		t.Fatalf("member %+v", m)
	}
	guest := member
	guest.Principal.Guest = true
	if g := forms.Fill(guest, *f.deps, forms.FillParams{Form: form}); g.Problem == "" || len(g.Fields) != 0 {
		t.Fatalf("a guest got an internal form: %+v", g)
	}
	// a field added since publishing shows in the draft only, and an
	// enum's options come with its editor
	f.ok("record.create", "", map[string]any{"entity": forms.EntityField, "values": map[string]any{
		"form": form, "kind": "enum", "label": "Size", "options": []any{map[string]any{"id": "s", "name": "Small"}, map[string]any{"id": "l"}},
	}})
	f.settle()
	if n := len(forms.Fill(args(), *f.deps, forms.FillParams{Form: form}).Fields); n != 3 {
		t.Fatalf("published view changed: %d fields", n)
	}
	d := forms.Fill(args(), *f.deps, forms.FillParams{Form: form, Draft: true})
	last := d.Fields[len(d.Fields)-1]
	if len(d.Fields) != 4 || last.Editor == nil || len(last.Editor.Options) != 2 || last.Editor.Options[1].Name != "l" {
		t.Fatalf("draft %+v", d.Fields)
	}
	// unpublished
	f.ok(forms.UnpublishID, form, map[string]any{})
	f.settle()
	if u := forms.Fill(args(), *f.deps, forms.FillParams{Form: form}); u.Problem == "" {
		t.Fatalf("an unpublished form can be filled in")
	}
	// a new record of a type
	e := forms.Fill(args(), *f.deps, forms.FillParams{Entity: "task"})
	if e.Mode != "entity" || e.Title != "New task" || len(e.Fields) != 2 || e.Fields[1].Editor.Relation == nil {
		t.Fatalf("entity %+v", e)
	}
	e = forms.Fill(args(), *f.deps, forms.FillParams{Entity: "contact", Fields: []string{"name", "nope", "email", "name"}})
	if len(e.Fields) != 2 || e.Fields[0].ID != "name" || e.Fields[1].ID != "email" {
		t.Fatalf("named fields %+v", e.Fields)
	}
	if x := forms.Fill(args(), *f.deps, forms.FillParams{Entity: "nothing"}); x.Problem == "" {
		t.Fatal("an unknown type has a form")
	}
	if x := forms.Fill(args(), *f.deps, forms.FillParams{}); x.Problem == "" {
		t.Fatal("nothing chosen has a form")
	}
}
