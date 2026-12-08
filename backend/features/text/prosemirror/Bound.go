package prosemirror

import (
	"encoding/json"
	"strings"
)

// Bound blocks (forge 62m-1a): a boundTable or boundFigure holds a binding
// to live records in its attrs (`binding`, run as the reader by the
// editor) and the values as last written (`written`), which everything
// reading the file reads: its derived Markdown, plain text and HTML. Its
// content is its caption, so a tool can suggest one like any new block.

// Bound block types.
const (
	BoundTable  = "boundTable"
	BoundFigure = "boundFigure"
)

// BoundWritten is a bound block's values as last written.
type BoundWritten struct {
	// A table's columns and rows, each row's cells as text in column order
	Columns []BoundColumn `json:"columns,omitempty"`
	Rows    []BoundRow    `json:"rows,omitempty"`
	More    bool          `json:"more,omitempty"` // more rows match than were written
	// A figure's value, or its values by group
	Value  string       `json:"value,omitempty"`
	Groups []BoundGroup `json:"groups,omitempty"`
	At     string       `json:"at,omitempty"` // when they were written, RFC 3339
}

// BoundColumn is a written table's column.
type BoundColumn struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// BoundRow is a written table's row: its record and its cells.
type BoundRow struct {
	ID    string   `json:"id"`
	Cells []string `json:"cells"`
}

// BoundGroup is one group of a written figure.
type BoundGroup struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// Written reads a bound block's written values.
func Written(n Node) BoundWritten {
	var w BoundWritten
	if raw, err := json.Marshal(n.Attrs["written"]); err == nil {
		_ = json.Unmarshal(raw, &w)
	}
	return w
}

// IsBound tells whether a node is a bound block.
func IsBound(n Node) bool { return n.Type == BoundTable || n.Type == BoundFigure }

// boundGrid is a bound block's written values as a header and rows of
// text; nil for a figure with a single value.
func boundGrid(n Node) [][]string {
	w := Written(n)
	if n.Type == BoundFigure {
		if len(w.Groups) == 0 {
			return nil
		}
		grid := [][]string{{"", "Value"}}
		for _, g := range w.Groups {
			key := g.Key
			if key == "" {
				key = "None"
			}
			grid = append(grid, []string{key, g.Value})
		}
		return grid
	}
	if len(w.Columns) == 0 {
		return nil
	}
	head := make([]string, len(w.Columns))
	for i, c := range w.Columns {
		head[i] = c.Name
		if head[i] == "" {
			head[i] = c.ID
		}
	}
	grid := [][]string{head}
	for _, r := range w.Rows {
		row := make([]string, len(w.Columns))
		copy(row, r.Cells)
		grid = append(grid, row)
	}
	return grid
}

// bound renders a bound block as Markdown: its caption in bold, then its
// rows as a table, or a figure's value after its caption.
func (r *renderer) bound(n Node) string {
	caption := strings.TrimSpace(strings.ReplaceAll(r.inline(n.Content), "\n", " "))
	w := Written(n)
	grid := boundGrid(n)
	if n.Type == BoundFigure && grid == nil {
		value := w.Value
		if value == "" {
			value = "—"
		}
		if caption == "" {
			return value
		}
		return "**" + caption + "**: " + value
	}
	var out []string
	if caption != "" {
		out = append(out, "**"+caption+"**")
	}
	switch {
	case len(grid) == 0:
		out = append(out, "*No rows*")
	default:
		width := len(grid[0])
		line := func(cells []string) string {
			esc := make([]string, width)
			for i := range esc {
				if i < len(cells) {
					esc[i] = strings.ReplaceAll(strings.ReplaceAll(cells[i], "\n", " "), "|", `\|`)
				}
			}
			return "| " + strings.Join(esc, " | ") + " |"
		}
		rows := []string{line(grid[0]), line(repeat("---", width))}
		for _, row := range grid[1:] {
			rows = append(rows, line(row))
		}
		if len(grid) == 1 {
			rows = append(rows, "", "*No rows*")
		}
		out = append(out, strings.Join(rows, "\n"))
		if w.More {
			out = append(out, "*More rows match.*")
		}
	}
	return strings.Join(out, "\n\n")
}

// boundPlain is a bound block's plain text: its caption, then each row's
// cells apart by tabs, or the figure's value.
func boundPlain(caption string, n Node) []string {
	var out []string
	if caption != "" {
		out = append(out, caption)
	}
	grid := boundGrid(n)
	if grid == nil {
		if v := Written(n).Value; v != "" {
			out = append(out, v)
		}
		return out
	}
	for _, row := range grid {
		out = append(out, strings.Join(row, "\t"))
	}
	return out
}

// boundHTML is a bound block as HTML: a figure with its caption and a
// table, or its value.
func (h *htmlRenderer) bound(b *strings.Builder, n Node) {
	b.WriteString(`<figure class="` + n.Type + `">`)
	if c := h.inline(n.Content); c != "" {
		b.WriteString("<figcaption>" + c + "</figcaption>")
	}
	grid := boundGrid(n)
	if grid == nil {
		b.WriteString("<p>" + esc(Written(n).Value) + "</p></figure>")
		return
	}
	b.WriteString("<table><thead><tr>")
	for _, c := range grid[0] {
		b.WriteString("<th>" + esc(c) + "</th>")
	}
	b.WriteString("</tr></thead><tbody>")
	for _, row := range grid[1:] {
		b.WriteString("<tr>")
		for _, c := range row {
			b.WriteString("<td>" + esc(c) + "</td>")
		}
		b.WriteString("</tr>")
	}
	b.WriteString("</tbody></table></figure>")
}

// BoundBlocks are a bound block as plain blocks of the values it last
// wrote: its caption in bold (with a lone figure's value) and a table, for
// writers that know no bound blocks, such as Word export (forge 62m-1b).
func BoundBlocks(n Node) []Node {
	caption := PlainText(Node{Type: "doc", Content: []Node{{Type: "paragraph", Content: n.Content}}})
	caption = strings.TrimSpace(caption)
	w := Written(n)
	text := caption
	if n.Type == BoundFigure && len(w.Groups) == 0 {
		v := w.Value
		if v == "" {
			v = "—"
		}
		if text != "" {
			text += ": "
		}
		text += v
	}
	var out []Node
	if text != "" {
		out = append(out, Node{Type: "paragraph", Content: []Node{{Type: "text", Text: text, Marks: []Mark{{Type: "bold"}}}}})
	}
	grid := boundGrid(n)
	if len(grid) == 0 {
		return out
	}
	table := Node{Type: "table"}
	for i, row := range grid {
		r := Node{Type: "tableRow"}
		for _, cell := range row {
			typ := "tableCell"
			if i == 0 {
				typ = "tableHeader"
			}
			p := Node{Type: "paragraph"}
			if cell != "" {
				p.Content = []Node{{Type: "text", Text: cell}}
			}
			r.Content = append(r.Content, Node{Type: typ, Content: []Node{p}})
		}
		table.Content = append(table.Content, r)
	}
	return append(out, table)
}
