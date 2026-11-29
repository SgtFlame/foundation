package teams

import (
	"html"
	"regexp"
	"strconv"
	"strings"
)

// Text: Graph's message HTML to and from chat.messaging's Markdown.

var (
	atTag      = regexp.MustCompile(`(?is)<at\s+id="?(\d+)"?[^>]*>(.*?)</at>`)
	anchor     = regexp.MustCompile(`(?is)<a\s[^>]*href="([^"]*)"[^>]*>(.*?)</a>`)
	keyTag     = regexp.MustCompile(`(?is)<span[^>]*data-axiom-key="([^"]*)"[^>]*>\s*</span>`)
	attachTag  = regexp.MustCompile(`(?is)<attachment[^>]*>\s*</attachment>`)
	breaks     = regexp.MustCompile(`(?is)<br\s*/?>|</p>\s*<p[^>]*>|</div>\s*<div[^>]*>`)
	anyTag     = regexp.MustCompile(`(?s)<[^>]*>`)
	ourMention = regexp.MustCompile(`@([0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12})\b`)
	mdLink     = regexp.MustCompile(`\[([^\]]+)\]\((https?://[^\s)]+)\)`)
	bareURL    = regexp.MustCompile(`https?://[^\s<]+`)
)

// keySpan is the empty element a post carries its key in.
func keySpan(key string) string {
	return `<span data-axiom-key="` + html.EscapeString(key) + `"></span>`
}

// FromTeams turns a message body into Markdown and the key our post
// carries: <at id="n"> is @ and the mentioned user's id, a link is a
// Markdown link, paragraphs and breaks are new lines, other tags go.
func FromTeams(content, contentType string, mentions []gMention) (text, key string) {
	if !strings.EqualFold(contentType, "html") {
		return strings.TrimSpace(content), ""
	}
	if m := keyTag.FindStringSubmatch(content); m != nil {
		key = html.UnescapeString(m[1])
	}
	s := keyTag.ReplaceAllString(content, "")
	s = attachTag.ReplaceAllString(s, "")
	byID := map[int]string{}
	for _, m := range mentions {
		if m.Mentioned.User != nil {
			byID[m.ID] = m.Mentioned.User.ID
		}
	}
	s = atTag.ReplaceAllStringFunc(s, func(t string) string {
		m := atTag.FindStringSubmatch(t)
		n, _ := strconv.Atoi(m[1])
		if id, ok := byID[n]; ok {
			return "@" + id
		}
		return "@" + anyTag.ReplaceAllString(m[2], "")
	})
	s = anchor.ReplaceAllStringFunc(s, func(t string) string {
		m := anchor.FindStringSubmatch(t)
		label := anyTag.ReplaceAllString(m[2], "")
		if html.UnescapeString(label) == html.UnescapeString(m[1]) {
			return m[1]
		}
		return "[" + label + "](" + m[1] + ")"
	})
	s = breaks.ReplaceAllString(s, "\n")
	s = anyTag.ReplaceAllString(s, "")
	return strings.TrimSpace(html.UnescapeString(s)), key
}

// mention is a chatMessageMention a post sends.
type mention struct {
	ID          int    `json:"id"`
	MentionText string `json:"mentionText"`
	Mentioned   struct {
		User struct {
			ID               string `json:"id"`
			DisplayName      string `json:"displayName"`
			UserIdentityType string `json:"userIdentityType"`
		} `json:"user"`
	} `json:"mentioned"`
}

// ToTeams turns Markdown into a message body: escaped, @<user id> as an
// <at> mention named from names (the user id when unknown), [text](url)
// and bare URLs as links, new lines as breaks.
func ToTeams(s string, names map[string]string) (string, []mention) {
	var mentions []mention
	type link struct{ label, url string }
	var links []link
	s = mdLink.ReplaceAllStringFunc(s, func(t string) string {
		m := mdLink.FindStringSubmatch(t)
		links = append(links, link{m[1], m[2]})
		return "\x00" + strconv.Itoa(len(links)-1) + "\x00"
	})
	s = bareURL.ReplaceAllStringFunc(s, func(u string) string {
		links = append(links, link{u, u})
		return "\x00" + strconv.Itoa(len(links)-1) + "\x00"
	})
	s = html.EscapeString(s)
	s = ourMention.ReplaceAllStringFunc(s, func(t string) string {
		id := strings.ToLower(t[1:])
		name := names[id]
		if name == "" {
			name = id
		}
		var mn mention
		mn.ID, mn.MentionText = len(mentions), name
		mn.Mentioned.User.ID, mn.Mentioned.User.DisplayName, mn.Mentioned.User.UserIdentityType = id, name, "aadUser"
		mentions = append(mentions, mn)
		return `<at id="` + strconv.Itoa(mn.ID) + `">` + html.EscapeString(name) + `</at>`
	})
	for i, l := range links {
		s = strings.Replace(s, "\x00"+strconv.Itoa(i)+"\x00", `<a href="`+html.EscapeString(l.url)+`">`+html.EscapeString(l.label)+`</a>`, 1)
	}
	s = strings.ReplaceAll(s, "\n", "<br>")
	return s, mentions
}
