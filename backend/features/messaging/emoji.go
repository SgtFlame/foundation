package messaging

import "strings"

// Emoji names (forge 26h, shared from 26i): chat.messaging names a
// reaction by its emoji's short name, as Slack does; services that take
// Unicode (Discord, Teams) map with EmojiOf and NameOf.
var emojis = map[string]string{
	"thumbsup": "👍", "+1": "👍", "thumbsdown": "👎", "-1": "👎", "heart": "❤️", "smile": "😄", "laughing": "😆", "joy": "😂",
	"tada": "🎉", "eyes": "👀", "rocket": "🚀", "fire": "🔥", "pray": "🙏", "ok_hand": "👌", "raised_hands": "🙌", "clap": "👏",
	"white_check_mark": "✅", "heavy_check_mark": "✔️", "x": "❌", "thinking_face": "🤔", "wave": "👋", "100": "💯", "star": "⭐",
	"open_mouth": "😮", "cry": "😢", "angry": "😠",
}

// EmojiOf is the Unicode emoji of a short name, else the name as given
// (a custom emoji, such as Discord's name:id).
func EmojiOf(name string) string {
	name = strings.Trim(name, ":")
	if e, ok := emojis[name]; ok {
		return e
	}
	return name
}

// NameOf is the short name of a Unicode emoji (the longest when several
// name it), or the emoji itself.
func NameOf(emoji string) string {
	best := ""
	for n, e := range emojis {
		if e == emoji && (best == "" || len(n) > len(best) || (len(n) == len(best) && n < best)) {
			best = n
		}
	}
	if best == "" {
		return emoji
	}
	return best
}

// EmojiNames is every short name EmojiOf knows.
func EmojiNames() []string {
	out := make([]string, 0, len(emojis))
	for n := range emojis {
		out = append(out, n)
	}
	return out
}
