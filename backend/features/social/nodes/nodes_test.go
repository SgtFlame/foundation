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
