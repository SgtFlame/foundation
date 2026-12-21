package socialnodes

import (
	"encoding/base64"
	"github.com/SgtFlame/foundation/backend/features/kb/services/kbservice"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/cognition"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/social/contracttest"
)

// Images for a post reads PNGs from a Volume with their descriptions, and
// refuses a file that is not an image, a path outside the Volume and a
// Volume that does not exist.
func TestImages(t *testing.T) {
	base := t.TempDir()
	root := kbservice.TenantRoot(base, 1)
	_ = os.MkdirAll(root, 0o755)
	vol := filepath.Join(root, "marketing")
	_ = os.MkdirAll(filepath.Join(vol, "launch"), 0o755)
	_ = os.WriteFile(filepath.Join(vol, ".volume.json"), []byte(`{"id":"42"}`), 0o644)
	png, _ := base64.StdEncoding.DecodeString(contracttest.PNG)
	_ = os.WriteFile(filepath.Join(vol, "launch", "dot.png"), png, 0o644)
	_ = os.WriteFile(filepath.Join(vol, "notes.md"), []byte("# hi"), 0o644)
	reg := extensions.NewRegistry()
	reg.Declare(cognition.Nodes)
	Contribute(reg, func() string { return base })
	var nt cognition.NodeType
	for _, n := range cognition.Nodes.All(reg) {
		if n.ID == ImagesID {
			nt = n
		}
	}
	run := func(files any, alts any) cognition.Values {
		out, _, err := nt.Run(&cognition.Exec{Principal: features.LocalPrincipal()}, cognition.Values{"files": files, "alts": alts})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	out := run([]any{map[string]any{"volumeId": "42", "path": "launch/dot.png"}}, []any{"A dot"})
	ims, _ := out["images"].([]any)
	if out["problem"] != "" || len(ims) != 1 {
		t.Fatalf("%v", out)
	}
	im := ims[0].(map[string]any)
	if im["name"] != "dot.png" || im["contentType"] != "image/png" || im["data"] != contracttest.PNG || im["alt"] != "A dot" {
		t.Fatalf("%v", im)
	}
	if out := run(nil, nil); out["problem"] != "" || len(out["images"].([]any)) != 0 {
		t.Fatalf("no images: %v", out)
	}
	for _, c := range []struct {
		file map[string]any
		want string
	}{
		{map[string]any{"volumeId": "42", "path": "notes.md"}, "is not a PNG"},
		{map[string]any{"volumeId": "42", "path": "../../etc/x.png"}, "cannot be found"},
		{map[string]any{"volumeId": "7", "path": "launch/dot.png"}, "cannot be found"},
	} {
		if out := run([]any{c.file}, nil); !strings.Contains(out["problem"].(string), c.want) {
			t.Errorf("%v: %v", c.file, out)
		}
	}
}

// Posts as shown keeps each post's text and its images' fingerprints, and
// tells how posts differ from what a request showed (forge 66c-4).
func TestPostsShown(t *testing.T) {
	base := t.TempDir()
	vol := filepath.Join(kbservice.TenantRoot(base, 1), "marketing")
	_ = os.MkdirAll(vol, 0o755)
	_ = os.WriteFile(filepath.Join(vol, ".volume.json"), []byte(`{"id":"42"}`), 0o644)
	png, _ := base64.StdEncoding.DecodeString(contracttest.PNG)
	_ = os.WriteFile(filepath.Join(vol, "dot.png"), png, 0o644)
	reg := extensions.NewRegistry()
	reg.Declare(cognition.Nodes)
	Contribute(reg, func() string { return base })
	var nt cognition.NodeType
	for _, n := range cognition.Nodes.All(reg) {
		if n.ID == ShownID {
			nt = n
		}
	}
	run := func(posts, requests any) cognition.Values {
		t.Helper()
		out, _, err := nt.Run(&cognition.Exec{Principal: features.LocalPrincipal()}, cognition.Values{"posts": posts, "requests": requests})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	rec := func(id, text, file string) map[string]any {
		r := map[string]any{"_id": id, "network": "bluesky", "text": text, "body": "ignored"}
		if file != "" {
			r["images"], r["alts"] = []any{map[string]any{"volumeId": "42", "path": file}}, []any{" A dot "}
		}
		return r
	}
	out := run([]any{rec("p1", "Hello", "dot.png"), rec("p2", "Hi", "")}, nil)
	shown := out["shown"].([]any)
	im := shown[0].(map[string]any)["images"].([]any)[0].(map[string]any)
	if out["problem"] != "" || len(shown) != 2 || im["alt"] != "A dot" || im["name"] != "dot.png" || len(im["hash"].(string)) != 64 {
		t.Fatalf("%v", out)
	}
	if ims := shown[1].(map[string]any)["images"].([]any); len(ims) != 0 {
		t.Fatalf("%v", ims)
	}
	requests := []any{map[string]any{"_id": "r1", "posts": shown}, map[string]any{"_id": "old"}}
	differs := func(posts ...any) (changed, added []any) {
		t.Helper()
		d := run(posts, requests)["differs"].(map[string]any)
		if _, ok := d["old"]; ok || d["r1"] == nil {
			t.Fatalf("%v", d)
		}
		r := d["r1"].(map[string]any)
		return r["changed"].([]any), r["added"].([]any)
	}
	same := func(name string, got []any, want ...string) {
		t.Helper()
		ok := len(got) == len(want)
		for i := 0; ok && i < len(got); i++ {
			ok = got[i] == want[i]
		}
		if !ok {
			t.Errorf("%s: %v, want %v", name, got, want)
		}
	}
	c, a := differs(rec("p1", "Hello", "dot.png"), rec("p2", "Hi", ""))
	same("nothing changed", c)
	same("nothing added", a)
	c, _ = differs(rec("p1", "Hello!", "dot.png"), rec("p2", "Hi", ""))
	same("text", c, "p1")
	c, a = differs(rec("p1", "Hello", ""), rec("p3", "New", ""))
	same("image taken off", c, "p1")
	same("a new post", a, "p3")
	_ = os.WriteFile(filepath.Join(vol, "dot.png"), append(png, 0), 0o644)
	c, _ = differs(rec("p1", "Hello", "dot.png"))
	same("image replaced", c, "p1")
	if p := run([]any{rec("p1", "Hello", "gone.png")}, nil)["problem"].(string); !strings.Contains(p, "image 1, gone.png, cannot be found") {
		t.Errorf("problem %q", p)
	}
}
