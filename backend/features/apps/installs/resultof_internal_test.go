package installs

import (
	"testing"

	"github.com/SgtFlame/foundation/backend/features/cognition"
)

func TestResultOfPassages(t *testing.T) {
	out := resultOf("nexus", cognition.Values{
		"channel": map[string]any{"id": "c1"},
		"summary": "Read 2 messages in #general",
		"passages": []any{
			map[string]any{"id": "m1", "title": "#general › Ann", "text": "Ship it Friday", "link": "workbench:nexusChannel/c1?message=m1", "entity": "nexusMessage", "recordId": "m1"},
			map[string]any{"id": "m2", "text": "  "},
			map[string]any{"recordId": "m3", "text": "Agreed"},
		},
	})
	if out.Summary != "Read 2 messages in #general" || out.Content["summary"] != nil {
		t.Fatalf("summary: %q, content %v", out.Summary, out.Content)
	}
	if out.Content["passages"] != 2 || out.Content["channel"] == nil {
		t.Fatalf("content: %v", out.Content)
	}
	if len(out.Segments) != 2 {
		t.Fatalf("segments: %+v", out.Segments)
	}
	s := out.Segments[0]
	if s.SourceID != "app:nexus" || s.ID != "m1" || s.Key != "m1" || s.Location.Link != "workbench:nexusChannel/c1?message=m1" || s.Location.Entity != "nexusMessage" || s.Location.RecordID != "m1" || s.Title != "#general › Ann" {
		t.Fatalf("first: %+v", s)
	}
	if s := out.Segments[1]; s.ID != "m3" || s.Title != "m3" || s.Text != "Agreed" {
		t.Fatalf("second: %+v", s)
	}
	if out := resultOf("x", cognition.Values{"a": 1}); out.Segments != nil || out.Content["passages"] != nil {
		t.Fatalf("plain: %+v", out)
	}
}
