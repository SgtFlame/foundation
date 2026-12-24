package messaging_test

import (
	"testing"

	"github.com/SgtFlame/foundation/backend/features/messaging"
)

// Any emoji the picker offers has a name for a service that takes only
// names, and comes back as itself.
func TestShortNames(t *testing.T) {
	for in, want := range map[string]string{"👍": "thumbsup", "😁": "grin", "🥳": "partying_face", ":tada:": "tada", "axiom_logo": "axiom_logo"} {
		if got := messaging.ShortNameOf(in); got != want {
			t.Errorf("ShortNameOf(%s) = %s, want %s", in, got, want)
		}
	}
	for in, want := range map[string]string{"thumbsup": "thumbsup", "+1": "+1", "+1::skin-tone-3": "+1", "grin": "😁", "axiom_logo": "axiom_logo"} {
		if got := messaging.ReactionOf(in); got != want {
			t.Errorf("ReactionOf(%s) = %s, want %s", in, got, want)
		}
	}
	for _, n := range messaging.EmojiNames() {
		if got := messaging.ExpandShortcodes(":" + n + ":"); got != messaging.EmojiOf(n) {
			t.Errorf(":%s: is %s in the full list and %s in EmojiOf", n, got, messaging.EmojiOf(n))
		}
	}
}

func TestExpandShortcodes(t *testing.T) {
	for in, want := range map[string]string{
		":grin::tada: done":          "😁🎉 done",
		"(:+1::skin-tone-2:)":        "(👍)",
		"at 10:30:15, ratio 3:100:2": "at 10:30:15, ratio 3:100:2",
		"https://a.b/:x: :nosuch:":   "https://a.b/:x: :nosuch:",
		"say `:grin:` for :grin:":    "say `:grin:` for 😁",
		"```\n:x:\n```\n:x:":         "```\n:x:\n```\n❌",
		"café:grin: :grin:":          "café😁 😁",
	} {
		if got := messaging.ExpandShortcodes(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}
