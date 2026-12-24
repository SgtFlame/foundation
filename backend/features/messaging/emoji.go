package messaging

import (
	_ "embed"
	"regexp"
	"strings"
	"sync"
)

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

// Every emoji with its short names, Slack's first, written with the
// browser's list by frontend/common/scripts/emoji-data.mjs (forge 68y-1).
//
//go:embed emoji_names.txt
var emojiNames string

var allEmoji = sync.OnceValue(func() (t struct{ name, char map[string]string }) {
	t.name, t.char = map[string]string{}, map[string]string{}
	for line := range strings.Lines(emojiNames) {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		t.name[f[0]] = f[1]
		for _, n := range f[1:] {
			t.char[n] = f[0]
		}
	}
	return t
})

// ShortNameOf is the short name of any Unicode emoji, for a service that
// takes no others (Slack), else what was given (a name, or a custom emoji).
func ShortNameOf(emoji string) string {
	emoji = strings.Trim(emoji, ":")
	if n := NameOf(emoji); n != emoji {
		return n
	}
	if n, ok := allEmoji().name[emoji]; ok {
		return n
	}
	return emoji
}

// ReactionOf is how chat.messaging carries a reaction a service gave by its
// short name: the name when it is one of EmojiNames, else the emoji it
// names, else the name (a custom emoji). A skin tone (::skin-tone-2) is
// dropped.
func ReactionOf(name string) string {
	name, _, _ = strings.Cut(strings.Trim(name, ":"), "::")
	if _, ok := emojis[name]; ok {
		return name
	}
	if e, ok := allEmoji().char[name]; ok {
		return e
	}
	return name
}

var (
	codeSpan  = regexp.MustCompile("(?s)```.*?(?:```|$)|`[^`\n]*`")
	shortcode = regexp.MustCompile(`:([\w+-]+):(?::skin-tone-[2-6]:)?`)
)

// ExpandShortcodes puts the emoji in place of each :name: in a text, as a
// service that sends them so means it (Slack); code, times such as
// 10:30:15 and names nobody knows stay as they are.
func ExpandShortcodes(s string) string {
	var b strings.Builder
	at := 0
	for _, c := range append(codeSpan.FindAllStringIndex(s, -1), []int{len(s), len(s)}) {
		b.WriteString(expandPlain(s[at:c[0]]))
		b.WriteString(s[c[0]:c[1]])
		at = c[1]
	}
	return b.String()
}

func expandPlain(s string) string {
	var b strings.Builder
	at := 0
	for _, m := range shortcode.FindAllStringSubmatchIndex(s, -1) {
		e, ok := allEmoji().char[s[m[2]:m[3]]]
		// at is where the last emoji's name ended, so :a::b: is two
		if ok && m[0] > at {
			before := s[m[0]-1]
			ok = before != ':' && before != '/' && before != '_' && (before < '0' || before > '9') && (before|0x20 < 'a' || before|0x20 > 'z')
		}
		if !ok {
			continue
		}
		b.WriteString(s[at:m[0]])
		b.WriteString(e)
		at = m[1]
	}
	b.WriteString(s[at:])
	return b.String()
}
