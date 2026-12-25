package forms

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"

	"github.com/SgtFlame/foundation/backend/features/live"
	"github.com/SgtFlame/foundation/backend/features/records"
	"github.com/SgtFlame/foundation/backend/features/records/data"
)

// Going back to the published form (forge 45h). A definition holds each
// field under its record's id, so the records can be made to match it
// again: those that differ are written, those it lacks deleted, and those
// that are gone made again under the same id, which keeps the conditions
// and the answers that name them.

// Same tells whether two definitions make the same form: the same settings,
// fields in the same order and targets in any order.
func Same(a, b Definition) bool { return bytes.Equal(canonical(a), canonical(b)) }

func canonical(d Definition) []byte {
	d.Fields = d.Order()
	d.Targets = slices.Clone(d.Targets)
	slices.SortStableFunc(d.Targets, func(a, b Target) int { return strings.Compare(a.ID, b.ID) })
	raw, _ := json.Marshal(d)
	// A default is kept as it was written: compare values, not spelling
	var v map[string]any
	_ = json.Unmarshal(raw, &v)
	for _, k := range []string{"pages", "targets", "fields"} {
		if l, ok := v[k].([]any); !ok || len(l) == 0 {
			delete(v, k)
		}
	}
	out, _ := json.Marshal(v)
	return out
}

// Published is the definition a form serves, or false when it serves none.
func Published(form data.Record) (Definition, bool) {
	var def Definition
	if records.IsNull(form["published"]) || json.Unmarshal(form["published"], &def) != nil || def.Entity == "" {
		return Definition{}, false
	}
	return def, true
}

// fieldValues are a formsField record's values for f, null where f has none
// so that what was set since is cleared.
func fieldValues(f Field) map[string]any {
	v := map[string]any{"page": f.Page, "kind": f.Kind, "label": f.Label, "help": f.Help, "required": f.Required, "fromQuery": f.FromQuery,
		"validation": nil, "options": nil, "condition": nil, "target": nil, "default": nil}
	if f.Validation != nil {
		v["validation"] = f.Validation
	}
	if len(f.Options) > 0 {
		v["options"] = f.Options
	}
	if f.Condition != nil {
		v["condition"] = f.Condition
	}
	if f.Target != nil {
		v["target"] = f.Target
	}
	if len(f.Default) > 0 {
		v["default"] = f.Default
	}
	return v
}

func decideRevert(d live.Decision, deps data.Deps) ([]live.NewEvent, []live.Problem) {
	form, ps := formOf(d)
	if ps != nil {
		return nil, ps
	}
	var a struct{ Definition *Definition }
	if err := json.Unmarshal(d.Args, &a); err != nil {
		return nil, problem("args.definition", "this is not a form's definition: "+err.Error(), "give {title, entity, match, pages, fields, targets} as forms.definition does")
	}
	want, ok := Published(form)
	if a.Definition != nil {
		want, ok = *a.Definition, true
	}
	if !ok {
		return nil, []live.Problem{{Path: "target", Code: "form_unpublished", Message: "this form is not published, so there is nothing to go back to"}}
	}
	now, err := Load(d.ServiceArgs, deps, form)
	if err != nil {
		return nil, problem("", "the form's fields cannot be read: "+err.Error(), "")
	}
	want.ID = now.ID
	b := data.NewBatch(d, deps)
	write := func(typ, id string, args map[string]any) []live.Problem {
		raw, _ := json.Marshal(args)
		_, ps := b.Write(typ, id, raw)
		return ps
	}

	// The form's own settings
	set := map[string]any{}
	if want.Title != now.Title {
		set["title"] = want.Title
	}
	if want.Entity != now.Entity {
		set["entity"] = want.Entity
	}
	if want.Match != now.Match {
		set["match"] = want.Match
	}
	if !slices.Equal(want.Pages, now.Pages) {
		set["pages"] = nil
		if len(want.Pages) > 0 {
			set["pages"] = want.Pages
		}
	}
	if len(set) > 0 {
		if ps := write("record.update", now.ID, map[string]any{"entity": EntityForm, "set": set}); ps != nil {
			return nil, ps
		}
	}

	// Its fields, and their order when it is not the same
	fields, was := want.Order(), now.Order()
	order := !slices.EqualFunc(fields, was, func(a, b Field) bool { return a.ID == b.ID })
	for _, f := range was {
		if !slices.ContainsFunc(fields, func(w Field) bool { return w.ID == f.ID }) {
			if ps := write("record.delete", f.ID, map[string]any{"entity": EntityField}); ps != nil {
				return nil, ps
			}
		}
	}
	for i, f := range fields {
		if !live.ValidToken(f.ID) || slices.ContainsFunc(fields[:i], func(e Field) bool { return e.ID == f.ID }) {
			return nil, problem("args.definition.fields", "each field needs an id of its own", "")
		}
		if at := slices.IndexFunc(was, func(e Field) bool { return e.ID == f.ID }); at < 0 {
			v := fieldValues(f)
			v["form"] = now.ID
			if ps := write("record.create", f.ID, map[string]any{"entity": EntityField, "values": v}); ps != nil {
				return nil, ps
			}
		} else if !Same(Definition{Fields: []Field{f}}, Definition{Fields: []Field{was[at]}}) {
			if ps := write("record.update", f.ID, map[string]any{"entity": EntityField, "set": fieldValues(f)}); ps != nil {
				return nil, ps
			}
		}
		if order {
			move := map[string]any{"entity": EntityField, "field": "rank"}
			if i > 0 {
				move["after"] = fields[i-1].ID
			}
			if ps := write("record.move", f.ID, move); ps != nil {
				return nil, ps
			}
		}
	}

	// Its extra targets, known by their targetId
	if ps := revertTargets(d, deps, now, want, write); ps != nil {
		return nil, ps
	}
	return b.Events, nil
}

func revertTargets(d live.Decision, deps data.Deps, now, want Definition, write func(typ, id string, args map[string]any) []live.Problem) []live.Problem {
	of, _ := json.Marshal(now.ID)
	res, err := data.Find(d.ServiceArgs, deps.For(d.ServiceArgs), data.Query{Entity: EntityTarget, Where: map[string]json.RawMessage{"form": of}})
	if err != nil {
		return problem("", "the form's targets cannot be read: "+err.Error(), "")
	}
	kept := map[string]bool{}
	for _, r := range res.Records {
		var rec, target string
		_ = json.Unmarshal(r["_id"], &rec)
		_ = json.Unmarshal(r["targetId"], &target)
		at := slices.IndexFunc(want.Targets, func(t Target) bool { return t.ID == target })
		if at < 0 || kept[target] {
			if ps := write("record.delete", rec, map[string]any{"entity": EntityTarget}); ps != nil {
				return ps
			}
			continue
		}
		kept[target] = true
		if t := want.Targets[at]; !slices.Contains(now.Targets, t) {
			if ps := write("record.update", rec, map[string]any{"entity": EntityTarget, "set": map[string]any{"entity": t.Entity, "match": t.Match, "link": t.Link}}); ps != nil {
				return ps
			}
		}
	}
	for _, t := range want.Targets {
		if kept[t.ID] {
			continue
		}
		if ps := write("record.create", "", map[string]any{"entity": EntityTarget, "values": map[string]any{"form": now.ID, "targetId": t.ID, "entity": t.Entity, "match": t.Match, "link": t.Link}}); ps != nil {
			return ps
		}
	}
	return nil
}
