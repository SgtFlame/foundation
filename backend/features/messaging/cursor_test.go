package messaging_test

import (
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/messaging"
)

// A digest cursor tells what was posted, edited, reacted to or deleted in
// its window since it was made, and refuses itself past its age.
func TestDigestCursor(t *testing.T) {
	now := time.Unix(1_790_000_000, 0)
	a := messaging.Message{ID: "1", Text: "a"}
	b := messaging.Message{ID: "2", Text: "b"}
	cur := messaging.NewDigestCursor(now, "", []messaging.Message{a, b})
	c, err := messaging.ParseDigestCursor(cur, now.Add(time.Hour), 24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if c.Oldest != "1" {
		t.Fatalf("oldest %q", c.Oldest)
	}
	if ch, del := c.Changes([]messaging.Message{a, b}); len(ch) != 0 || len(del) != 0 {
		t.Fatalf("nothing changed, yet %v %v", ch, del)
	}
	b2 := b
	b2.Reactions = []messaging.Reaction{{Emoji: "thumbsup", Count: 1}}
	n := messaging.Message{ID: "3", Text: "new"}
	ch, del := c.Changes([]messaging.Message{b2, n})
	if len(ch) != 2 || ch[0].ID != "2" || ch[1].ID != "3" || len(del) != 1 || del[0] != "1" {
		t.Fatalf("changes %v deleted %v", ch, del)
	}
	_, err = messaging.ParseDigestCursor(cur, now.Add(25*time.Hour), 24*time.Hour)
	if e := connectors.AsError(err); e == nil || e.Code != connectors.CodeInvalid || !strings.Contains(e.Message, messaging.CodeCursorExpired) {
		t.Fatalf("an old cursor gave %v", err)
	}
	if _, err := messaging.ParseDigestCursor("not-a-cursor", now, 0); connectors.AsError(err) == nil {
		t.Fatal("garbage was taken as a cursor")
	}
}
