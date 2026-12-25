package forms_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/SgtFlame/foundation/backend/features/forms"
)

// form.revert drops every unpublished change at once, and puts back a
// definition it is given (forge 45h).
func TestRevert(t *testing.T) {
	f := setup(t)
	form, ids := f.contactForm()
	view := func() forms.DefinitionView {
		t.Helper()
		f.settle()
		v, err := forms.View(args(), *f.deps, form)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	shape := func(v forms.DefinitionView) string {
		raw, _ := json.Marshal(map[string]any{"title": str(v.Form, "title"), "pages": v.Form["pages"], "fields": v.Fields, "targets": v.Targets})
		return string(raw)
	}
	published := view()
	if published.Changed {
		t.Fatal("a form just published has changes")
	}
	// What needs no publishing is no unpublished change
	f.ok("record.update", form, map[string]any{"entity": forms.EntityForm, "set": map[string]any{"submitText": "Join"}})
	if view().Changed {
		t.Fatal("the button's text counts as unpublished")
	}

	field := map[string]any{"entity": forms.EntityField}
	f.ok("record.delete", ids["name"], field)
	f.ok("record.update", ids["email"], map[string]any{"entity": forms.EntityField, "set": map[string]any{"label": "Address", "help": "Work", "options": []any{map[string]any{"id": "x"}}}})
	f.ok("record.move", ids["ask"], map[string]any{"entity": forms.EntityField, "field": "rank", "before": ids["email"], "set": map[string]any{"page": "p1"}})
	f.ok("record.create", "", map[string]any{"entity": forms.EntityField, "values": map[string]any{"form": form, "kind": "text", "label": "Extra"}})
	f.ok("record.update", form, map[string]any{"entity": forms.EntityForm, "set": map[string]any{"title": "Changed", "pages": []any{map[string]any{"id": "p1", "title": "One"}}}})
	f.settle()
	for _, r := range f.all(forms.EntityTarget) {
		f.ok("record.delete", str(r, "_id"), map[string]any{"entity": forms.EntityTarget})
	}
	changed := view()
	if !changed.Changed {
		t.Fatal("the changes are not seen")
	}

	f.ok(forms.RevertID, form, map[string]any{})
	back := view()
	if back.Changed || shape(back) != shape(published) {
		t.Fatalf("went back to\n%s\nnot\n%s", shape(back), shape(published))
	}
	if str(back.Form, "submitText") != "Join" {
		t.Fatal("the button's text went back too")
	}

	// Undo: the definition as it was before going back
	f.ok(forms.RevertID, form, map[string]any{"definition": map[string]any{
		"title": "Changed", "entity": "contact", "match": "email", "pages": changed.Form["pages"], "fields": changed.Fields, "targets": changed.Targets}})
	if again := view(); !again.Changed || shape(again) != shape(changed) {
		t.Fatalf("undone to\n%s\nnot\n%s", shape(again), shape(changed))
	}

	f.ok(forms.UnpublishID, form, map[string]any{})
	f.settle()
	if res := f.exec(forms.RevertID, form, map[string]any{}); res.Common.Code != 422 || !strings.Contains(fmt.Sprint(res.Problems), "form_unpublished") {
		t.Fatalf("nothing published: %d %+v", res.Common.Code, res.Problems)
	}
}
