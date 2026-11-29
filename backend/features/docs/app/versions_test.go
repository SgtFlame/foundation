package docsapp_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/docs"
	docsapp "github.com/SgtFlame/foundation/backend/features/docs/app"
	"github.com/SgtFlame/foundation/backend/features/kb/services/volumeservice"
	"github.com/SgtFlame/foundation/backend/features/records/data"
	"github.com/SgtFlame/foundation/backend/features/text"
)

func paragraphs(texts ...string) string {
	var blocks []string
	for _, t := range texts {
		blocks = append(blocks, fmt.Sprintf(`{"type":"paragraph","content":[{"type":"text","text":%q}]}`, t))
	}
	return `{"format":1,"doc":{"type":"doc","content":[` + strings.Join(blocks, ",") + `]}}`
}

// versions reads the versions query once as the local user.
func (s *stack) versions(page string) (string, []map[string]any) {
	s.t.Helper()
	raw, _ := json.Marshal(map[string]any{"page": page})
	v, _, failed := s.subs.Once(s.args(), docsapp.AppID+".versions", raw)
	if failed != nil {
		s.t.Fatalf("versions: %s", failed.Message)
	}
	b, _ := json.Marshal(v)
	type list struct {
		Access   string           `json:"access"`
		Versions []map[string]any `json:"versions"`
	}
	var out struct {
		list
		Result *list `json:"result"`
	}
	_ = json.Unmarshal(b, &out)
	if out.Result != nil {
		return out.Result.Access, out.Result.Versions
	}
	return out.Access, out.Versions
}

func (s *stack) deps() docs.Deps {
	return docs.Deps{Root: s.root, Records: s.data, Files: s.files, Collab: s.rooms()}
}

// A page saved keeps a version with who edited, at most every
// versionMinutes; a version is named, compared with the page now and
// restored, the restore keeping what was there as a version too (forge
// 35b-4).
func TestVersions(t *testing.T) {
	s := newStack(t)
	s.rooms()
	s.runTriggers()
	page := s.create("", "Plan")
	file := filepath.Join(s.volume, docs.PagesFolder, page+".doc.json")
	save := func(doc string, by ...uint64) {
		if err := os.WriteFile(file, []byte(doc), 0o644); err != nil {
			t.Fatal(err)
		}
		s.events.Publish(volumeservice.FileEvent{Op: volumeservice.FileChanged, File: file, By: by})
	}

	save(paragraphs("First draft."), 1)
	var first map[string]any
	t.Cleanup(func() {
		if t.Failed() || os.Getenv("DUMP_JOBS") != "" {
			s.dumpJobs()
			res, err := data.Find(s.args(), s.data, data.Query{Entity: docs.EntityVersion})
			t.Logf("versions stored: %+v %v", res.Records, err)
			a, vs := s.versions(page)
			t.Logf("query: %q %v", a, vs)
		}
	})
	until(t, "a version is kept as the page is saved", func() bool {
		_, vs := s.versions(page)
		if len(vs) == 1 {
			first = vs[0]
		}
		return len(vs) == 1
	})
	if fmt.Sprint(first["authors"]) != "[1]" {
		t.Errorf("the version's authors are %v", first["authors"])
	}
	until(t, "the page's editors are cleared", func() bool { return len(asList(s.page(page)["editors"])) == 0 })

	// Saved again within versionMinutes: no new version
	save(paragraphs("Second draft.", "With more."), 1)
	until(t, "the second save is marked", func() bool { return strings.HasPrefix(fmt.Sprint(s.page(page)["hash"]), hashOf(file)) })
	if _, vs := s.versions(page); len(vs) != 1 {
		t.Fatalf("%d versions within versionMinutes", len(vs))
	}

	// Named
	id := fmt.Sprint(first["_id"])
	s.do("docs.version.name", id, map[string]any{"name": "Kickoff"})
	until(t, "the version is named", func() bool {
		_, vs := s.versions(page)
		return len(vs) == 1 && vs[0]["name"] == "Kickoff"
	})

	// Compared: as text.diff gives it
	d, err := s.deps().Diff(s.args(), id)
	if err != nil {
		t.Fatal(err)
	}
	if want := text.Diff("First draft.\n", "Second draft.\n\nWith more.\n", "lines"); d.Before != "First draft.\n" || len(d.Hunks) != len(want) || d.Hunks[0].After != want[0].After {
		t.Errorf("diff %+v, want hunks %+v", d, want)
	}

	// Restored with nobody in the room: the file is the version's again
	if _, err := s.deps().Restore(s.args(), id); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(file)
	if !strings.Contains(string(raw), "First draft.") || strings.Contains(string(raw), "Second draft.") {
		t.Fatalf("the restored file: %s", raw)
	}

	// Someone who may only read the page sees no versions and may not restore
	stranger := features.Principal{Kind: features.PrincipalUser, UserID: 5, TenantID: features.LocalTenantID}
	if _, err := s.deps().Restore(features.ServiceArgs{Ctx: s.args().Context(), Principal: stranger}, id); err == nil {
		t.Error("a stranger restored a version")
	}
	if res := s.try("docs.version.name", id, map[string]any{"name": ""}); res.Common.Code >= 300 {
		t.Errorf("clearing the name: %s", res.Common.Message)
	}
}

func asList(v any) []any {
	l, _ := v.([]any)
	return l
}

func hashOf(file string) string {
	s, ok := docs.SavedPage(filepath.Dir(filepath.Dir(filepath.Dir(file))), file)
	if !ok {
		return "?"
	}
	return s.Hash
}

// dumpJobs logs the jobs' states, to see why a trigger failed.
func (s *stack) dumpJobs() {
	raw, _ := json.Marshal(map[string]any{})
	v, _, _ := s.subs.Once(s.args(), "jobs.list", raw)
	b, _ := json.Marshal(v)
	type job struct {
		ID    string `json:"id"`
		Graph string `json:"graph"`
		Runs  []struct {
			RunID string `json:"runId"`
		} `json:"runs"`
	}
	one := map[string]job{}
	_ = json.Unmarshal(b, &one)
	list := map[string]map[string]job{"": one}
	for _, jobs := range list {
		for _, j := range jobs {
			for _, r := range j.Runs {
				raw, _ := json.Marshal(map[string]any{"id": j.ID, "runId": r.RunID})
				tr, _, failed := s.subs.Once(s.args(), "jobs.trace", raw)
				out, _ := json.Marshal(tr)
				if failed != nil {
					out = []byte(failed.Message)
				}
				if len(out) > 6000 {
					out = out[:6000]
				}
				s.t.Logf("%s %s: %s", j.Graph, r.RunID, out)
			}
		}
	}
}

// The pages query offers a page's Volume's pages, outside the trash, as the
// @ menu's page chips (forge 35b-4).
func TestPagesQuery(t *testing.T) {
	s := newStack(t)
	a := s.create("", "Alpha")
	s.create("", "Beta")
	gone := s.create("", "Gone")
	if res := s.try("docs.page.trash", gone, map[string]any{}); res.Common.Code >= 300 {
		t.Fatalf("trash: %s", res.Common.Message)
	}
	raw, _ := json.Marshal(map[string]any{"page": a})
	v, _, failed := s.subs.Once(s.args(), docsapp.AppID+".pages", raw)
	if failed != nil {
		t.Fatalf("pages: %s", failed.Message)
	}
	b, _ := json.Marshal(v)
	var titles []string
	for _, r := range regexp.MustCompile(`"title":"([^"]*)"`).FindAllStringSubmatch(string(b), -1) {
		titles = append(titles, r[1])
	}
	if strings.Join(titles, ",") != "Alpha,Beta" {
		t.Fatalf("pages: %s", b)
	}
}
