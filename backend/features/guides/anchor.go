package guides

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Anchor is a parsed anchor (forge 170k-1's grammar, the twin of
// frontend/common/src/guides/anchors.ts):
//
//	[layout:<id>/]tab:<kind>[#<object id>]  an open tab of a kind
//	[layout:<id>/]tabset:<ref>              a tabset: active, its id, or a tab kind
//	[layout:<id>/]dock:<ref>:<side>         a drop zone of a tabset
//	[layout:<id>/]splitter:<ref>:<side>     the splitter on a side of a tabset
//	[layout:<id>/]maximize:<ref>            a tabset's maximize button
//	[layout:<id>/]border:<side|tab id>      a border, or a border tab's button
//	graph:<graph>/node:<id>[/pin:<in|out>:<pin>] | graph:<graph>/edge:<from>-><to>
//	                                         (<graph> * is any open graph, <id> ~<node type>
//	                                         its newest node of that type, forge 170k-8)
//	anything else                            an element marked data-guide
type Anchor struct {
	Kind   string `json:"kind"` // tab, tabset, dock, splitter, maximize, border, node, edge, mark
	Layout string `json:"layout,omitempty"`
	Tab    string `json:"tab,omitempty"`
	Object string `json:"object,omitempty"`
	Tabset string `json:"tabset,omitempty"`
	Side   string `json:"side,omitempty"`
	Border string `json:"border,omitempty"`
	Graph  string `json:"graph,omitempty"`
	Node   string `json:"node,omitempty"`
	PinDir string `json:"pinDir,omitempty"`
	Pin    string `json:"pin,omitempty"`
	From   string `json:"from,omitempty"`
	To     string `json:"to,omitempty"`
	Name   string `json:"name,omitempty"` // a mark's
}

// MainLayout is the workbench's layout, the one an anchor names when it
// names none.
const MainLayout = "main"

var (
	sides       = []string{"left", "right", "top", "bottom"}
	dockSides   = []string{"left", "right", "top", "bottom", "center"}
	layoutKinds = []string{"tab", "tabset", "dock", "splitter", "maximize", "border"}
	pinRe       = regexp.MustCompile(`^pin:(in|out):(.+)$`)
)

func splitLast(s string) (string, string) {
	i := strings.LastIndex(s, ":")
	if i < 0 {
		return s, ""
	}
	return s[:i], s[i+1:]
}

// ParseAnchor reads an anchor; a malformed layout or graph anchor is an
// error naming what is wrong, and anything else is a mark.
func ParseAnchor(raw string) (Anchor, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return Anchor{}, fmt.Errorf("an anchor is not empty")
	}
	if strings.HasPrefix(s, "graph:") {
		return parseGraph(s)
	}
	layout, rest := MainLayout, s
	if strings.HasPrefix(s, "layout:") {
		slash := strings.Index(s, "/")
		if slash < 0 {
			return Anchor{}, fmt.Errorf("%s: a layout anchor goes on, e.g. layout:%s/tab:chat", s, s[7:])
		}
		layout, rest = s[7:slash], s[slash+1:]
		if layout == "" {
			return Anchor{}, fmt.Errorf("%s: the layout has no id", s)
		}
	}
	head, body, _ := strings.Cut(rest, ":")
	if !slices.Contains(layoutKinds, head) {
		if strings.HasPrefix(s, "layout:") {
			return Anchor{}, fmt.Errorf("%s: a layout anchor is a tab, tabset, dock, splitter, maximize or border", s)
		}
		return Anchor{Kind: "mark", Name: s}, nil
	}
	if body == "" {
		return Anchor{}, fmt.Errorf("%s: %s names what it is", s, head)
	}
	switch head {
	case "tab":
		if i := strings.LastIndex(body, "#"); i >= 0 {
			return Anchor{Kind: "tab", Layout: layout, Tab: body[:i], Object: body[i+1:]}, nil
		}
		return Anchor{Kind: "tab", Layout: layout, Tab: body}, nil
	case "tabset", "maximize":
		return Anchor{Kind: head, Layout: layout, Tabset: body}, nil
	case "border":
		return Anchor{Kind: "border", Layout: layout, Border: body}, nil
	case "dock":
		ts, side := splitLast(body)
		if ts == "" || !slices.Contains(dockSides, side) {
			return Anchor{}, fmt.Errorf("%s: a dock is dock:<tabset>:<left|right|top|bottom|center>", s)
		}
		return Anchor{Kind: "dock", Layout: layout, Tabset: ts, Side: side}, nil
	default:
		ts, side := splitLast(body)
		if ts == "" || !slices.Contains(sides, side) {
			return Anchor{}, fmt.Errorf("%s: a splitter is splitter:<tabset>:<left|right|top|bottom>", s)
		}
		return Anchor{Kind: "splitter", Layout: layout, Tabset: ts, Side: side}, nil
	}
}

func parseGraph(s string) (Anchor, error) {
	parts := strings.Split(s, "/")
	graph := parts[0][6:]
	if graph == "" || len(parts) < 2 {
		return Anchor{}, fmt.Errorf("%s: a graph anchor is graph:<graph>/node:<id> or graph:<graph>/edge:<from>-><to>", s)
	}
	if e, ok := strings.CutPrefix(parts[1], "edge:"); ok {
		from, to, _ := strings.Cut(e, "->")
		if from == "" || to == "" || len(parts) > 2 {
			return Anchor{}, fmt.Errorf("%s: an edge is edge:<from node>-><to node>", s)
		}
		return Anchor{Kind: "edge", Graph: graph, From: from, To: to}, nil
	}
	node, ok := strings.CutPrefix(parts[1], "node:")
	if !ok || node == "" {
		return Anchor{}, fmt.Errorf("%s: a graph anchor names a node or an edge", s)
	}
	if len(parts) == 2 {
		return Anchor{Kind: "node", Graph: graph, Node: node}, nil
	}
	m := pinRe.FindStringSubmatch(strings.Join(parts[2:], "/"))
	if m == nil {
		return Anchor{}, fmt.Errorf("%s: a pin is pin:<in|out>:<pin id>", s)
	}
	return Anchor{Kind: "node", Graph: graph, Node: node, PinDir: m[1], Pin: m[2]}, nil
}

// String writes an anchor back; ParseAnchor(a.String()) is a.
func (a Anchor) String() string {
	at := func(s string) string {
		if a.Layout == "" || a.Layout == MainLayout {
			return s
		}
		return "layout:" + a.Layout + "/" + s
	}
	switch a.Kind {
	case "tab":
		if a.Object != "" {
			return at("tab:" + a.Tab + "#" + a.Object)
		}
		return at("tab:" + a.Tab)
	case "tabset", "maximize":
		return at(a.Kind + ":" + a.Tabset)
	case "dock", "splitter":
		return at(a.Kind + ":" + a.Tabset + ":" + a.Side)
	case "border":
		return at("border:" + a.Border)
	case "node":
		s := "graph:" + a.Graph + "/node:" + a.Node
		if a.Pin != "" {
			s += "/pin:" + a.PinDir + ":" + a.Pin
		}
		return s
	case "edge":
		return "graph:" + a.Graph + "/edge:" + a.From + "->" + a.To
	}
	return a.Name
}

// MarkPrefixes are the kinds of marked element the workbench and its
// editors draw (data-guide="<prefix><name>"); Marks the single ones. A
// mark outside them is a problem for guide.check, since no page draws it.
var (
	MarkPrefixes = []string{"editors:", "sideview:", "section:", "sidebar:", "ui:", "forge:", "palette:", "inspector:"}
	Marks        = []string{"composer", "composer-send", "composer-mode", "account-menu", "workspace-menu", "notifications"}
)

// KnownMark tells whether a mark is one a page may draw.
func KnownMark(name string) bool {
	if slices.Contains(Marks, name) {
		return true
	}
	for _, p := range MarkPrefixes {
		if rest, ok := strings.CutPrefix(name, p); ok && rest != "" {
			return true
		}
	}
	return false
}
