package forms_test

import (
	"strings"
	"testing"

	"github.com/SgtFlame/foundation/backend/features/forms"
)

// The Share dialog's view (forge 45e-2): an internal form has nothing to
// share; a public one its link at the public address, the snippets that
// embed it and its QR code; no public address gives the path and says so;
// a replaced link changes them all.
func TestShare(t *testing.T) {
	f := setup(t)
	form, _ := f.contactForm()
	v, err := forms.Share(args(), *f.deps, form, "https://axiom.example/")
	if err != nil || v.Public || v.Link != "" || v.Problem == "" {
		t.Fatalf("internal %+v %v", v, err)
	}
	f.ok("record.update", form, map[string]any{"entity": forms.EntityForm, "set": map[string]any{"audience": "public"}})
	f.settle()
	v, _ = forms.Share(args(), *f.deps, form, "https://axiom.example/")
	if !v.Public || !v.Published || v.Token == "" || v.Problem != "" || v.Link != "https://axiom.example/f/"+v.Token {
		t.Fatalf("public %+v", v)
	}
	if v.Script != `<script src="`+v.Link+`/embed.js" async></script>` || !strings.HasPrefix(v.Iframe, `<iframe src="`+v.Link+`" title="Get in touch"`) {
		t.Fatalf("snippets %q %q", v.Script, v.Iframe)
	}
	if !strings.HasPrefix(v.QR, "data:image/svg+xml;base64,") || !strings.HasPrefix(v.QRSVG, "<svg") {
		t.Fatalf("qr %.60s", v.QR)
	}
	// no public address: the path alone, and why
	if n, _ := forms.Share(args(), *f.deps, form, ""); n.Link != "/f/"+v.Token || n.QR != "" || n.Problem == "" {
		t.Fatalf("no base %+v", n)
	}
	// a replaced link
	old := v.Token
	f.ok(forms.RotateTokenID, form, map[string]any{})
	f.settle()
	if r, _ := forms.Share(args(), *f.deps, form, "https://axiom.example"); r.Token == old || !strings.HasSuffix(r.Link, r.Token) {
		t.Fatalf("rotated %+v", r)
	}
	// unpublished: still the link, and a warning
	f.ok(forms.UnpublishID, form, map[string]any{})
	f.settle()
	if u, _ := forms.Share(args(), *f.deps, form, "https://axiom.example"); u.Published || u.Link == "" || u.Problem == "" {
		t.Fatalf("unpublished %+v", u)
	}
	if _, err := forms.Share(args(), *f.deps, "nope", ""); err == nil {
		t.Fatal("a missing form shared")
	}
}
