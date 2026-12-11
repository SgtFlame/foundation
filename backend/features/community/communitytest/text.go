package communitytest

import (
	"html"
	"regexp"
	"strings"
)

var (
	hrefRe = regexp.MustCompile(`(?i)<a\s[^>]*href="([^"]+)"`)
	urlRe  = regexp.MustCompile(`https?://[^\s<>"|)]+`)
	tagRe  = regexp.MustCompile(`<[^>]*>`)
	paraRe = regexp.MustCompile(`(?i)<(p|br)\s*/?>`)
)

// plain is a test text without its tags, as a site's plain text: <p> and
// <br> become new lines.
func plain(s string) string {
	s = paraRe.ReplaceAllString(s, "\n")
	s = html.UnescapeString(tagRe.ReplaceAllString(s, ""))
	lines := strings.Split(s, "\n")
	keep := lines[:0]
	for _, l := range lines {
		if l = strings.Join(strings.Fields(l), " "); l != "" {
			keep = append(keep, l)
		}
	}
	return strings.Join(keep, "\n")
}

// firstLink is the first outside link of a text: an <a href>, else a bare
// http(s) address.
func firstLink(s string) string {
	if m := hrefRe.FindStringSubmatch(s); m != nil {
		return html.UnescapeString(m[1])
	}
	return urlRe.FindString(s)
}
