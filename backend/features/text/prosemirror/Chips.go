package prosemirror

import (
	"net/url"
	"strings"
)

// Smart chips (forge 35b-4) are inline atoms {kind, entity, id, label,
// date}: a person (user), a date, or a record (a docs page, a CRM contact,
// a task) whose title the editor shows live. The derived Markdown writes a
// record's chip as a workbench: link with its title, so the model can follow
// it, a person's as @name and a date as its text. The browser's twin is
// frontend/common/src/editors/richtext/chips.ts; keep the two in step.

// ChipHref is the workbench: link a record's chip opens, "" for any other.
func ChipHref(n Node) string {
	if n.attr("kind") != "record" || n.attr("entity") == "" || n.attr("id") == "" {
		return ""
	}
	return "workbench:" + url.PathEscape(n.attr("entity")) + "/" + url.PathEscape(n.attr("id"))
}

// ChipText is a chip as plain text.
func ChipText(n Node) string {
	label := n.attr("label")
	switch n.attr("kind") {
	case "user":
		if label == "" {
			label = n.attr("id")
		}
		return "@" + label
	case "date":
		if label == "" {
			return n.attr("date")
		}
		return label
	}
	if label == "" {
		label = n.attr("id")
	}
	return label
}

// ChipMarkdown is a chip in the derived Markdown.
func ChipMarkdown(n Node) string {
	if href := ChipHref(n); href != "" {
		label := n.attr("label")
		if label == "" {
			label = "Untitled"
		}
		return "[" + strings.NewReplacer("[", "\\[", "]", "\\]").Replace(label) + "](" + href + ")"
	}
	return escape(ChipText(n))
}
