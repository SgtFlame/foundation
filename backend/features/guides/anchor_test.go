package guides

import (
	"strings"
	"testing"
)

// The same cases as frontend/common/src/guides/anchors.test.ts.
func TestAnchors(t *testing.T) {
	ok := map[string]Anchor{
		"tab:chat":                       {Kind: "tab", Layout: "main", Tab: "chat"},
		"tab:markdown#markdown-12":       {Kind: "tab", Layout: "main", Tab: "markdown", Object: "markdown-12"},
		"layout:md-12/tab:source":        {Kind: "tab", Layout: "md-12", Tab: "source"},
		"tabset:active":                  {Kind: "tabset", Layout: "main", Tabset: "active"},
		"dock:chat:right":                {Kind: "dock", Layout: "main", Tabset: "chat", Side: "right"},
		"dock:app:tasks:main:center":     {Kind: "dock", Layout: "main", Tabset: "app:tasks:main", Side: "center"},
		"splitter:chat:left":             {Kind: "splitter", Layout: "main", Tabset: "chat", Side: "left"},
		"maximize:chat":                  {Kind: "maximize", Layout: "main", Tabset: "chat"},
		"border:right":                   {Kind: "border", Layout: "main", Border: "right"},
		"graph:g1/node:n2":               {Kind: "node", Graph: "g1", Node: "n2"},
		"graph:g1/node:n2/pin:out:value": {Kind: "node", Graph: "g1", Node: "n2", PinDir: "out", Pin: "value"},
		"graph:g1/edge:n1->n2":           {Kind: "edge", Graph: "g1", From: "n1", To: "n2"},
		"editors:open-chat":              {Kind: "mark", Name: "editors:open-chat"},
		"ui:lessons.newSection":          {Kind: "mark", Name: "ui:lessons.newSection"},
		"composer":                       {Kind: "mark", Name: "composer"},
	}
	for raw, want := range ok {
		got, err := ParseAnchor(raw)
		if err != nil {
			t.Errorf("%s: %v", raw, err)
			continue
		}
		if got != want {
			t.Errorf("%s: %+v, not %+v", raw, got, want)
		}
		if got.String() != raw {
			t.Errorf("%s written back as %s", raw, got.String())
		}
	}
	bad := map[string]string{
		"":                      "not empty",
		"dock:chat:middle":      "a dock is",
		"splitter:chat:center":  "a splitter is",
		"layout:x":              "goes on",
		"layout:x/composer":     "a layout anchor is",
		"graph:g1":              "a graph anchor is",
		"graph:g1/edge:n1":      "an edge is",
		"graph:g1/node:n1/pin:": "a pin is",
		"tab:":                  "names what it is",
	}
	for raw, want := range bad {
		if _, err := ParseAnchor(raw); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, not an error saying %q", raw, err, want)
		}
	}
	if !KnownMark("ui:lessons.done") || !KnownMark("composer") || KnownMark("ui:") || KnownMark("nowhere") {
		t.Error("KnownMark")
	}
}
