package records

import (
	"encoding/json"
	"testing"
)

// An address that would run code never reaches the record; its text and every
// other link do.
func TestRichTextKeepsNoScriptAddress(t *testing.T) {
	link := func(href string) string {
		h, _ := json.Marshal(href)
		return `{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"press","marks":[{"type":"bold"},{"type":"link","attrs":{"href":` + string(h) + `}}]}]}]}`
	}
	marks := func(doc string) int {
		var v any
		if err := json.Unmarshal([]byte(doc), &v); err != nil {
			t.Fatal(err)
		}
		out, err := checkRichText(v)
		if err != nil {
			t.Fatal(err)
		}
		text := out.(map[string]any)["content"].([]any)[0].(map[string]any)["content"].([]any)[0].(map[string]any)
		if text["text"] != "press" {
			t.Errorf("the text went with the link: %v", text)
		}
		return len(text["marks"].([]any))
	}
	for _, href := range []string{"javascript:alert(1)", " JavaScript:alert(1)", "java\tscript:alert(1)", "\x01javascript:alert(1)", "vbscript:x", "data:text/html,<script>1</script>"} {
		if n := marks(link(href)); n != 1 {
			t.Errorf("%q was kept", href)
		}
	}
	for _, href := range []string{"https://example.com/a?b=javascript:c", "mailto:a@example.com", "workbench:nexusChannel/1", "tel:123", "/page", "#part", ""} {
		if n := marks(link(href)); n != 2 {
			t.Errorf("%q was taken out", href)
		}
	}
	var v any
	_ = json.Unmarshal([]byte(`{"type":"doc","content":[{"type":"embed","attrs":{"url":"javascript:1"}},{"type":"image","attrs":{"src":"data:image/png;base64,AA"}}]}`), &v)
	out, err := checkRichText(v)
	if err != nil {
		t.Fatal(err)
	}
	c := out.(map[string]any)["content"].([]any)
	if u := c[0].(map[string]any)["attrs"].(map[string]any)["url"]; u != "" {
		t.Errorf("an embed kept %q", u)
	}
	if s := c[1].(map[string]any)["attrs"].(map[string]any)["src"]; s != "data:image/png;base64,AA" {
		t.Errorf("a picture lost its address: %q", s)
	}
}
