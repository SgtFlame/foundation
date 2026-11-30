package docsapp_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/cognition"
	"github.com/SgtFlame/foundation/backend/features/records/data"
)

// databases reads the databases query once as the local user.
func (s *stack) databases(page string) (string, []map[string]any) {
	s.t.Helper()
	raw, _ := json.Marshal(map[string]any{"page": page})
	v, _, failed := s.subs.Once(s.args(), "docs.databases", raw)
	if failed != nil {
		s.t.Fatalf("databases: %s", failed.Message)
	}
	b, _ := json.Marshal(v)
	type list struct {
		Access    string           `json:"access"`
		Databases []map[string]any `json:"databases"`
	}
	var out struct {
		list
		Result *list `json:"result"`
	}
	_ = json.Unmarshal(b, &out)
	if out.Result != nil {
		return out.Result.Access, out.Result.Databases
	}
	return out.Access, out.Databases
}

func (s *stack) record(entity, id string) map[string]any {
	_ = s.p.Settle(context.Background(), features.LocalTenantID, data.Projector)
	r, _, err := data.Get(s.args(), s.data, entity, id)
	if err != nil || r == nil {
		return nil
	}
	out := map[string]any{}
	for k, v := range r {
		var x any
		_ = json.Unmarshal(v, &x)
		out[k] = x
	}
	return out
}

func viewsOf(db map[string]any) []string {
	var out []string
	list, _ := db["views"].([]any)
	for _, v := range list {
		m, _ := v.(map[string]any)
		out = append(out, fmt.Sprintf("%v:%v", m["name"], m["type"]))
	}
	return out
}

// A database in a page: its rows' entity type made at runtime, a first
// Table view, properties added and renamed, rows whose pages stay out of
// the tree, views added, changed and removed (never the last); someone
// who may not change the page may not make one (forge 35c-3).
func TestDatabases(t *testing.T) {
	s := newStack(t)
	page := s.create("", "Projects")

	out := s.call("docs-createDatabase", cognition.Values{"page": page, "name": "Roadmap"})
	db, _ := out["database"].(string)
	entity, _ := out["entity"].(string)
	if db == "" || !strings.HasPrefix(entity, "ud_") {
		t.Fatalf("createDatabase: %v", out)
	}
	access, dbs := s.databases(page)
	if access != "write" || len(dbs) != 1 || dbs[0]["name"] != "Roadmap" || dbs[0]["entity"] != entity || fmt.Sprint(viewsOf(dbs[0])) != "[Table:table]" {
		t.Fatalf("databases: %s %v", access, dbs)
	}

	// A Status property, then a row with it
	status := map[string]any{"name": "Status", "type": "enum", "options": []any{map[string]any{"id": "todo", "name": "To do"}, map[string]any{"id": "done", "name": "Done"}}}
	if out := s.call("docs-addProperty", cognition.Values{"database": db, "property": status}); out["error"] != nil {
		t.Fatalf("addProperty: %v", out)
	}
	row := s.call("docs-addRow", cognition.Values{"database": db, "title": "Launch", "values": map[string]any{"status": "todo"}})
	rowID, _ := row["id"].(string)
	rowPage, _ := row["page"].(string)
	if rowID == "" || rowPage == "" {
		t.Fatalf("addRow: %v", row)
	}
	r := s.record(entity, rowID)
	if r == nil || r["name"] != "Launch" || r["status"] != "todo" || r["page"] != rowPage {
		t.Fatalf("the row: %v", r)
	}
	if p := s.page(rowPage); p == nil || p["database"] != db || p["parent"] != page || p["title"] != "Launch" {
		t.Fatalf("the row's page: %v", p)
	}
	if titles := s.titles(page); len(titles) != 0 {
		t.Errorf("the row's page is in the tree: %v", titles)
	}
	if n := s.page(page)["childCount"]; n != float64(0) && n != nil {
		t.Errorf("the row's page was counted on the database's page: %v", n)
	}

	// The property renamed; the name and the page link stay
	if out := s.call("docs-updateProperty", cognition.Values{"database": db, "field": "status", "changes": map[string]any{"name": "Stage"}}); out["error"] != nil {
		t.Fatalf("updateProperty: %v", out)
	}
	if out := s.call("docs-removeProperty", cognition.Values{"database": db, "field": "name"}); out["error"] == nil {
		t.Errorf("the name property was removed: %v", out)
	}

	// Views: a board by Stage, filtered, then removed; the last stays
	board := s.do("docs.view.add", "boardView", map[string]any{"database": db, "type": "board", "group": "status"})
	s.do("docs.view.update", board, map[string]any{"filter": map[string]any{"field": "status", "op": "eq", "value": "todo"}, "name": "Open work"})
	_, dbs = s.databases(page)
	if fmt.Sprint(viewsOf(dbs[0])) != "[Table:table Open work:board]" {
		t.Fatalf("views: %v", viewsOf(dbs[0]))
	}
	if v := s.record("docsView", board); v == nil || v["group"] != "status" || v["filter"] == nil {
		t.Fatalf("the board: %v", v)
	}
	views, _ := dbs[0]["views"].([]any)
	table := fmt.Sprint(views[0].(map[string]any)["_id"])
	s.do("docs.view.remove", board, map[string]any{})
	if res := s.try("docs.view.remove", table, map[string]any{}); res.Common.Code < 300 {
		t.Errorf("the last view was removed")
	}
	if res := s.try("docs.view.add", "", map[string]any{"database": db, "type": "chart"}); res.Common.Code < 300 {
		t.Errorf("a chart view was added")
	}

	// Someone who may not change the page makes no database
	if out := s.callAs(person(42), "docs-createDatabase", cognition.Values{"page": page}); out["error"] == nil {
		t.Errorf("a stranger made a database: %v", out)
	}
}

// The createDatabase tool makes a database with its properties and views
// in one call, as chat and agents make one (forge 35e), and says what it
// could not add.
func TestCreateDatabaseTool(t *testing.T) {
	s := newStack(t)
	page := s.create("", "Team wiki")
	props := []any{
		map[string]any{"id": "status", "name": "Status", "type": "enum", "options": []any{map[string]any{"id": "planned", "name": "Planned"}, map[string]any{"id": "active", "name": "Active"}, map[string]any{"id": "done", "name": "Done"}}},
		map[string]any{"id": "owner", "name": "Owner", "type": "relation", "relation": map[string]any{"entity": "user"}},
		map[string]any{"id": "due", "name": "Due date", "type": "date"},
	}
	out := s.call("fn-docs-createDatabase", cognition.Values{"page": page, "name": "Projects", "properties": props, "views": []any{map[string]any{"type": "board", "group": "status"}}})
	db, _ := out["database"].(string)
	entity, _ := out["entity"].(string)
	if db == "" || entity == "" || fmt.Sprint(out["problems"]) != "[]" {
		t.Fatalf("createDatabase: %v", out)
	}
	_, dbs := s.databases(page)
	if len(dbs) != 1 || dbs[0]["name"] != "Projects" || fmt.Sprint(viewsOf(dbs[0])) != "[Table:table Board:board]" {
		t.Fatalf("databases: %v", dbs)
	}
	views, _ := dbs[0]["views"].([]any)
	if g := views[1].(map[string]any)["group"]; g != "status" {
		t.Errorf("the board groups by %v", g)
	}
	row := s.call("docs-addRow", cognition.Values{"database": db, "title": "Launch", "values": map[string]any{"status": "active", "due": "2026-12-15", "owner": fmt.Sprint(person(1).Principal.UserID)}})
	r := s.record(entity, fmt.Sprint(row["id"]))
	if r == nil || r["status"] != "active" || r["due"] != "2026-12-15" || r["owner"] == nil {
		t.Fatalf("a row with the properties: %v %v", row, r)
	}

	// A property it cannot add is named, and the rest still made
	out = s.call("fn-docs-createDatabase", cognition.Values{"page": page, "name": "Odd", "properties": []any{map[string]any{"name": "Weird", "type": "nosuchtype"}}, "views": []any{map[string]any{"type": "chart"}}})
	if out["database"] == nil || !strings.Contains(fmt.Sprint(out["problems"]), "property Weird") || !strings.Contains(fmt.Sprint(out["problems"]), "view chart") {
		t.Errorf("the problems: %v", out)
	}
	// Someone who may not change the page makes nothing
	if out := s.callAs(person(42), "fn-docs-createDatabase", cognition.Values{"page": page, "name": "Nope"}); out["error"] == nil {
		t.Errorf("a stranger made a database: %v", out)
	}
}
