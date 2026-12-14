package docs

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/records"
	"github.com/SgtFlame/foundation/backend/features/records/data"
	"github.com/SgtFlame/foundation/backend/features/text/prosemirror"
)

// Bound blocks (forge 62m-1a): a page's boundTable or boundFigure holds a
// binding to live records, never free SQL. The editor runs it as whoever
// has the page open; Written runs it once as the caller, for the values a
// block keeps (its derived Markdown's text) and for docs.bind.

// Binding is a bound block's binding: a table's records.find query and
// columns, or a figure's records.aggregate spec.
type Binding struct {
	Entity string                     `json:"entity"`
	Where  map[string]json.RawMessage `json:"where,omitempty"`
	Filter *data.Filter               `json:"filter,omitempty"`
	// A table's sort, columns (field ids; the title field when empty),
	// row limit and the enum field it shows as status chips
	Sort    []data.Sort `json:"sort,omitempty"`
	Columns []string    `json:"columns,omitempty"`
	Limit   int         `json:"limit,omitempty"`
	Status  string      `json:"status,omitempty"`
	// A figure's grouping and aggregates (count when empty)
	GroupBy    string           `json:"groupBy,omitempty"`
	Aggregates []data.Aggregate `json:"aggregates,omitempty"`
}

// Bound tables show at most MaxBoundRows rows, DefaultBoundRows when the
// binding names no limit.
const (
	DefaultBoundRows = 20
	MaxBoundRows     = 200
)

// CheckBinding checks a binding for a block of the type, as the caller:
// the entity type is published and readable, and its fields exist. It
// returns the binding with its defaults filled (columns, limit,
// aggregates).
func CheckBinding(args features.ServiceArgs, d data.Deps, typ string, b Binding) (Binding, records.EntityType, error) {
	if typ != prosemirror.BoundTable && typ != prosemirror.BoundFigure {
		return b, records.EntityType{}, log.Code("bad_binding").Errorf("a bound block is a %s or a %s", prosemirror.BoundTable, prosemirror.BoundFigure)
	}
	e, problems := data.Entity(args, d.Projections, b.Entity)
	if problems != nil {
		return b, e, log.Code("entity_not_found").Errorf("%s", problems[0].Message)
	}
	resource := records.Resource(args.Principal, b.Entity)
	if err := authz.Check(args.Context(), args.Principal, "record.read", resource).Err("record.read", resource); err != nil {
		return b, e, err
	}
	field := func(id, what string) (records.Field, error) {
		f, _, ok := e.FieldByID(id)
		if !ok || f.Hidden {
			return f, log.Code("field_not_found").Errorf("%s has no field %q (%s)", e.Name, id, what)
		}
		return f, nil
	}
	if typ == prosemirror.BoundTable {
		if len(b.Columns) == 0 {
			if e.TitleField == "" {
				return b, e, log.Code("bad_binding").Errorf("name the columns: %s has no title field", e.Name)
			}
			b.Columns = []string{e.TitleField}
		}
		for _, c := range b.Columns {
			if _, err := field(c, "a column"); err != nil {
				return b, e, err
			}
		}
		if b.Status != "" {
			f, err := field(b.Status, "the status")
			if err != nil {
				return b, e, err
			}
			if f.Type != "enum" {
				return b, e, log.Code("bad_binding").Errorf("the status %q is a %s field, not an enum", b.Status, f.Type)
			}
		}
		if b.Limit <= 0 {
			b.Limit = DefaultBoundRows
		}
		b.Limit = min(b.Limit, MaxBoundRows)
		for _, s := range b.Sort {
			if _, err := field(s.Field, "the sort"); err != nil {
				return b, e, err
			}
		}
		return b, e, nil
	}
	if b.GroupBy != "" {
		if _, err := field(b.GroupBy, "the grouping"); err != nil {
			return b, e, err
		}
	}
	if len(b.Aggregates) == 0 {
		b.Aggregates = []data.Aggregate{{Op: "count"}}
	}
	for _, a := range b.Aggregates {
		if !slices.Contains(data.AggregateOps, a.Op) {
			return b, e, log.Code("bad_binding").Errorf("%q is not an aggregate (%s)", a.Op, strings.Join(data.AggregateOps, ", "))
		}
		if a.Op != "count" {
			if _, err := field(a.Field, "an aggregate"); err != nil {
				return b, e, err
			}
		}
	}
	return b, e, nil
}

// Written runs a binding once as the caller and gives the values a block
// of the type keeps: a table's columns and rows as text, or a figure's
// value or values by group.
func Written(args features.ServiceArgs, d data.Deps, typ string, b Binding) (prosemirror.BoundWritten, error) {
	b, e, err := CheckBinding(args, d, typ, b)
	if err != nil {
		return prosemirror.BoundWritten{}, err
	}
	w := prosemirror.BoundWritten{At: time.Now().UTC().Format(time.RFC3339)}
	if typ == prosemirror.BoundFigure {
		sum, err := data.Summarize(args, d, data.Aggregation{Entity: b.Entity, Where: b.Where, Filter: b.Filter, GroupBy: b.GroupBy, Aggregates: b.Aggregates})
		if err != nil {
			return w, err
		}
		a := b.Aggregates[0]
		name := a.As
		if name == "" {
			name = a.Op
			if a.Field != "" {
				name += "_" + a.Field
			}
		}
		af, _, _ := e.FieldByID(a.Field)
		value := func(g data.Group) string { return figureText(af, a.Op, g.Values[name]) }
		if b.GroupBy == "" {
			if len(sum.Groups) > 0 {
				w.Value = value(sum.Groups[0])
			} else {
				w.Value = figureText(af, a.Op, nil)
			}
			return w, nil
		}
		gf, _, _ := e.FieldByID(b.GroupBy)
		for _, g := range sum.Groups {
			w.Groups = append(w.Groups, prosemirror.BoundGroup{Key: CellText(gf, g.Key, nil), Value: value(g)})
		}
		return w, nil
	}
	fields := slices.Clone(b.Columns)
	if b.Status != "" && !slices.Contains(fields, b.Status) {
		fields = append(fields, b.Status)
	}
	var expand []string
	for _, c := range b.Columns {
		if f, _, _ := e.FieldByID(c); f.Type == "relation" {
			expand = append(expand, c)
		}
	}
	res, err := data.Find(args, d, data.Query{Entity: b.Entity, Where: b.Where, Filter: b.Filter, Sort: b.Sort, Limit: b.Limit, Fields: fields, Expand: expand})
	if err != nil {
		return w, err
	}
	for _, c := range b.Columns {
		f, _, _ := e.FieldByID(c)
		w.Columns = append(w.Columns, prosemirror.BoundColumn{ID: c, Name: f.Name})
	}
	for _, r := range res.Records {
		row := prosemirror.BoundRow{ID: rawString(r["_id"])}
		var expanded map[string]json.RawMessage
		_ = json.Unmarshal(r["_expanded"], &expanded)
		for _, c := range b.Columns {
			f, _, _ := e.FieldByID(c)
			row.Cells = append(row.Cells, CellText(f, r[c], expanded[c]))
		}
		w.Rows = append(w.Rows, row)
	}
	w.More = res.Next != ""
	return w, nil
}

// CellText is a field's value as a bound table shows it: an option's
// name, a related record's title, Yes or No, a date as written, items
// joined; empty for none. expanded is the relation's expansion, if any.
func CellText(f records.Field, raw, expanded json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	switch f.Type {
	case "enum":
		return optionName(f, rawString(raw))
	case "multiEnum":
		var ids []string
		_ = json.Unmarshal(raw, &ids)
		names := make([]string, len(ids))
		for i, id := range ids {
			names[i] = optionName(f, id)
		}
		return strings.Join(names, ", ")
	case "bool":
		if string(raw) == "true" {
			return "Yes"
		}
		return "No"
	case "money":
		return MoneyText(rawString(raw), f.Currency)
	case "date":
		return DateText(rawString(raw))
	case "dateTime", "createdAt", "updatedAt":
		return DateTimeText(rawString(raw))
	case "relation":
		if len(expanded) > 0 && string(expanded) != "null" {
			var one map[string]any
			if json.Unmarshal(expanded, &one) == nil {
				return titleOf(one)
			}
			var many []map[string]any
			if json.Unmarshal(expanded, &many) == nil {
				titles := make([]string, 0, len(many))
				for _, m := range many {
					titles = append(titles, titleOf(m))
				}
				return strings.Join(titles, ", ")
			}
		}
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var list []any
	if json.Unmarshal(raw, &list) == nil {
		parts := make([]string, len(list))
		for i, v := range list {
			parts[i] = fmt.Sprint(v)
		}
		return strings.Join(parts, ", ")
	}
	return string(raw)
}

// figureText is an aggregate's value as a figure shows it: a sum of money
// with its currency, a count as a whole number, none as an em dash.
func figureText(f records.Field, op string, raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		if op == "count" || op == "sum" {
			return "0"
		}
		return "—"
	}
	s := rawString(raw)
	if f.Type == "money" && op != "count" {
		return MoneyText(s, f.Currency)
	}
	return s
}

// The written forms below are twins of bound.ts's (moneyText, dateText,
// dateTimeText): a block's written values are compared with what the
// browser works out, so both must give the same string, in no one's zone
// and no one's language.

var currencySymbols = map[string]string{"USD": "$", "EUR": "€", "GBP": "£", "JPY": "¥"}

// MoneyText is a money value as a bound block shows it: $1,200 or
// $1,200.50 with a known symbol, else 1,200 CHF; a value that is not a
// number as it is.
func MoneyText(v, currency string) string {
	n, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
	if err != nil {
		if currency == "" {
			return v
		}
		return v + " " + currency
	}
	neg := n < 0
	if neg {
		n = -n
	}
	cents := int64(math.Round(n * 100))
	whole, frac := cents/100, cents%100
	digits := strconv.FormatInt(whole, 10)
	var b strings.Builder
	for i, c := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	num := b.String()
	if frac != 0 {
		num += fmt.Sprintf(".%02d", frac)
	}
	sign := ""
	if neg {
		sign = "-"
	}
	if sym, ok := currencySymbols[currency]; ok {
		return sign + sym + num
	}
	if currency == "" {
		return sign + num
	}
	return sign + num + " " + currency
}

var monthNames = [...]string{"Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"}

// DateText is a date (2026-12-08) as Dec 8, 2026; anything else as it is.
func DateText(v string) string {
	if len(v) < 10 {
		return v
	}
	t, err := time.Parse("2006-01-02", v[:10])
	if err != nil {
		return v
	}
	return fmt.Sprintf("%s %d, %d", monthNames[t.Month()-1], t.Day(), t.Year())
}

// DateTimeText is an instant as Dec 8, 2026, 20:14 UTC, to the minute;
// anything else as it is.
func DateTimeText(v string) string {
	t, err := time.Parse(time.RFC3339Nano, v)
	if err != nil {
		return v
	}
	t = t.UTC()
	return fmt.Sprintf("%s %d, %d, %02d:%02d UTC", monthNames[t.Month()-1], t.Day(), t.Year(), t.Hour(), t.Minute())
}

func optionName(f records.Field, id string) string {
	for _, o := range f.Options {
		if o.ID == id {
			return o.Name
		}
	}
	return id
}

func titleOf(m map[string]any) string {
	for _, k := range []string{"_title", "title", "name", "displayName", "username"} {
		if s, ok := m[k].(string); ok && s != "" {
			return s
		}
	}
	return fmt.Sprint(m["_id"])
}

func rawString(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return strings.Trim(string(raw), `"`)
}

// BoundNode is a bound block of the type with its caption, binding and
// written values, as docs.bind adds it.
func BoundNode(typ, caption string, b Binding, w prosemirror.BoundWritten) prosemirror.Node {
	var binding, written map[string]any
	raw, _ := json.Marshal(b)
	_ = json.Unmarshal(raw, &binding)
	raw, _ = json.Marshal(w)
	_ = json.Unmarshal(raw, &written)
	n := prosemirror.Node{Type: typ, Attrs: map[string]any{"binding": binding, "written": written}}
	if caption != "" {
		n.Content = []prosemirror.Node{{Type: "text", Text: caption}}
	}
	return n
}

// WriteBound runs each top-level bound block's binding once as the caller
// and keeps its values in the block (forge 66e-1), as the editor does when
// a reader opens the page: a page a graph makes (a monthly report) then
// holds its numbers before anyone opens it. A block whose binding fails
// keeps no values and its problem is given, in the document's order.
func WriteBound(args features.ServiceArgs, d data.Deps, doc prosemirror.Node) (prosemirror.Node, []string) {
	var problems []string
	for i, n := range doc.Content {
		if n.Type != prosemirror.BoundTable && n.Type != prosemirror.BoundFigure {
			continue
		}
		raw, _ := json.Marshal(n.Attrs["binding"])
		var b Binding
		if json.Unmarshal(raw, &b) != nil || b.Entity == "" {
			problems = append(problems, fmt.Sprintf("block %d has no binding", i))
			continue
		}
		w, err := Written(args, d, n.Type, b)
		if err != nil {
			problems = append(problems, fmt.Sprintf("block %d (%s): %v", i, b.Entity, err))
			continue
		}
		var written map[string]any
		raw, _ = json.Marshal(w)
		_ = json.Unmarshal(raw, &written)
		attrs := map[string]any{}
		for k, v := range n.Attrs {
			attrs[k] = v
		}
		attrs["written"] = written
		doc.Content[i].Attrs = attrs
	}
	return doc, problems
}
