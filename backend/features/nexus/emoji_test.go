package nexus_test

import (
	"encoding/json"
	"io/fs"
	"regexp"
	"testing"

	"github.com/SgtFlame/foundation/backend/features/messaging"
	"github.com/SgtFlame/foundation/backend/features/nexus"
)

// The bridge's graphs map emoji to chat.messaging's names with literals
// (expressions cannot call Go): they must agree with messaging.EmojiOf and
// messaging.NameOf.
func TestBridgeEmojiMaps(t *testing.T) {
	re := regexp.MustCompile(`let (names|chars) = (\{[^}]*\});`)
	seen := 0
	err := fs.WalkDir(nexus.Files(), "graphs", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(nexus.Files(), path)
		if err != nil {
			return err
		}
		var g struct {
			Nodes []struct {
				Config map[string]any `json:"config"`
			} `json:"nodes"`
		}
		if err := json.Unmarshal(b, &g); err != nil {
			return err
		}
		for _, n := range g.Nodes {
			expr, _ := n.Config["expr"].(string)
			for _, m := range re.FindAllStringSubmatch(expr, -1) {
				var lit map[string]string
				if err := json.Unmarshal([]byte(m[2]), &lit); err != nil {
					t.Fatalf("%s: %s is not a plain map: %v", path, m[1], err)
				}
				seen++
				for k, v := range lit {
					if m[1] == "names" && messaging.NameOf(k) != v || m[1] == "chars" && messaging.EmojiOf(k) != v {
						t.Errorf("%s: %s maps %q to %q", path, m[1], k, v)
					}
				}
				if m[1] == "chars" && len(lit) != len(messaging.EmojiNames()) {
					t.Errorf("%s: chars has %d names, messaging %d", path, len(lit), len(messaging.EmojiNames()))
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if seen < 3 {
		t.Fatalf("found %d emoji maps", seen)
	}
}
