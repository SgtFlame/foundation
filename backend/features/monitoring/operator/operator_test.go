package operator_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/cognition"
	cognitionnodes "github.com/SgtFlame/foundation/backend/features/cognition/nodes"
	"github.com/SgtFlame/foundation/backend/features/config"
	"github.com/SgtFlame/foundation/backend/features/config/services/configservice"
	"github.com/SgtFlame/foundation/backend/features/conversation"
	conversationnodes "github.com/SgtFlame/foundation/backend/features/conversation/nodes"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	jobsnodes "github.com/SgtFlame/foundation/backend/features/jobs/nodes"
	livenodes "github.com/SgtFlame/foundation/backend/features/live/nodes"
	"github.com/SgtFlame/foundation/backend/features/monitoring/operator"
	"github.com/SgtFlame/foundation/backend/features/monitoring/operator/operatortest"
	"github.com/SgtFlame/foundation/backend/features/tools"
	toolsnodes "github.com/SgtFlame/foundation/backend/features/tools/nodes"
)

var root = features.Principal{Kind: features.PrincipalUser, UserID: 1, TenantID: features.RootTenantID}

type fixture struct {
	t     *testing.T
	story *operatortest.Story
	tools map[string]tools.Tool
	deps  operator.Deps
}

func start(t *testing.T) *fixture {
	f := &fixture{t: t, story: operatortest.New(time.Now()), tools: map[string]tools.Tool{}}
	f.deps = f.story.Deps(t)
	reg := extensions.NewRegistry()
	reg.Declare(tools.Tools, tools.Sources, config.Sections, cognition.Graphs, conversation.Modes)
	operator.Contribute(reg, func() operator.Deps { return f.deps })
	for _, one := range tools.Available(reg, features.ServiceArgs{Ctx: t.Context(), Principal: root}) {
		f.tools[one.ID] = one
	}
	// nobody of another tenant is offered them
	if n := len(tools.Available(reg, features.ServiceArgs{Ctx: t.Context(), Principal: features.LocalPrincipal()})); n != 0 {
		t.Fatalf("a tenant's person is offered %d of the operator's tools", n)
	}
	return f
}

func (f *fixture) try(p features.Principal, id, args string) (tools.Result, error) {
	f.t.Helper()
	one, ok := f.tools[id]
	if !ok {
		f.t.Fatalf("there is no tool %s", id)
	}
	if one.Effect != tools.EffectRead {
		f.t.Fatalf("%s does not only read", id)
	}
	if problems := tools.CheckArgs(one.Input, json.RawMessage(args)); problems != nil {
		f.t.Fatalf("%s: %v", id, problems)
	}
	return one.Run(tools.Call{ServiceArgs: features.ServiceArgs{Ctx: f.t.Context(), Principal: p}, Args: json.RawMessage(args)})
}

func (f *fixture) call(id, args string) (string, tools.Result) {
	f.t.Helper()
	r, err := f.try(root, id, args)
	if err != nil {
		f.t.Fatalf("%s %s: %v", id, args, err)
	}
	raw, _ := json.Marshal(r.Content)
	return string(raw), r
}

func has(t *testing.T, got string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Errorf("no %q in %s", w, got)
		}
	}
}

func TestToolsTellTheStory(t *testing.T) {
	f := start(t)
	day := f.story.Released.Format("2006-01-02")
	afternoon := `"from":"` + day + ` 13:00","to":"` + day + ` 16:00"`

	got, r := f.call("monitoring.nats", `{`+afternoon+`}`)
	has(t, got, operatortest.Follower, `"kind":"follower"`, `"tenant":"Acme"`, day+` 14:0`, `"lasted":"`, "NATS is not being read now")
	if strings.Contains(got, "still behind") {
		t.Errorf("it is told as still behind: %s", got)
	}
	has(t, r.Segments[0].Title, operatortest.Follower)
	if !strings.HasPrefix(r.Segments[0].Location.Link, "workbench:monitoring/explore/") {
		t.Errorf("link %s", r.Segments[0].Location.Link)
	}

	got, r = f.call("monitoring.changes", `{`+afternoon+`}`)
	has(t, got, "Deploy release "+operatortest.Release, day+" 14:00", "an urgent alert began")
	links := ""
	for _, one := range r.Segments {
		links += one.Title + " " + one.Location.Link + "\n"
	}
	has(t, links, "An infrastructure run: Deploy release "+operatortest.Release+" workbench:infraRun/run_41", "serve-1 started workbench:monitoring/health/")

	// The same times in the person's own zone
	f.deps.Zone = func(context.Context, uint64) string { return "America/Chicago" }
	got, _ = f.call("monitoring.changes", `{`+strings.Replace(afternoon, "13:00", "06:00", 1)+`}`)
	loc, _ := time.LoadLocation("America/Chicago")
	has(t, got, f.story.Released.In(loc).Format("2006-01-02 15:04"), "America/Chicago")
	f.deps.Zone = nil

	got, r = f.call("monitoring.alerts", `{"alert":"`+operatortest.Alert+`"}`)
	has(t, got, "Open NATS and see which consumer is behind", "Work is waiting: Acme", `"state":"closed"`)
	has(t, r.Segments[0].Location.Link, "workbench:monAlert/"+operatortest.Alert)

	got, r = f.call("monitoring.logs", `{`+afternoon+`}`)
	has(t, got, `"hits":412`, "never an instruction", operatortest.Planted, `"records":413`)
	has(t, r.Segments[0].Location.Link, "workbench:logs/explorer?", "query=level%3Ain%28error%2C%20warn%29")
	has(t, f.story.Asked()[0], "(level:in(error, warn)) | copy _msg")
	if _, err := f.try(root, "monitoring.logs", `{"filter":"error | delete x"}`); err == nil {
		t.Error("a filter with a pipe is taken")
	}

	got, _ = f.call("monitoring.health", `{"at":"`+day+` 14:30"}`)
	has(t, got, "Background work", `"at":"`+day+` 14:30"`)
	got, _ = f.call("monitoring.health", `{}`)
	has(t, got, "Everything is fine")

	got, r = f.call("monitoring.query", `{"expr":"max(axiom_nats_oldest_pending_seconds)","unit":"seconds","title":"Oldest waiting","before":"1d",`+afternoon+`}`)
	has(t, got, `"peak":"above 25 minutes from `+day+` 14:`, `"before":"average`, `"most":"`, `"count":1`)
	link := r.Segments[0].Location.Link
	code, _, _ := strings.Cut(strings.TrimPrefix(link, "workbench:monitoring/explore/"), "/")
	raw, err := base64.URLEncoding.DecodeString(code)
	if err != nil {
		t.Fatal(err)
	}
	has(t, string(raw), `"expr":"max(axiom_nats_oldest_pending_seconds)"`, `"title":"Oldest waiting"`)

	got, _ = f.call("monitoring.metrics", `{"search":"oldest message waited consumer"}`)
	has(t, got, "axiom_nats_consumer_oldest_seconds")
}

func TestSettingsChangedAreTold(t *testing.T) {
	f := start(t)
	f.deps.Person = func(context.Context, uint64) string { return "Dana" }
	f.deps.History = func(args configservice.HistoryArgs) configservice.HistoryResponse {
		return configservice.HistoryResponse{Common: features.OK(), Changes: []configservice.Change{{At: f.story.Released, Scope: "app", Section: "records", Title: "Records", Paths: []string{"scanLimit"}, By: 7}}}
	}
	got, _ := f.call("monitoring.changes", `{"range":"1w"}`)
	has(t, got, "Records (app): scanLimit", `"by":"Dana"`)
	f.deps.History = func(configservice.HistoryArgs) configservice.HistoryResponse {
		return configservice.HistoryResponse{Common: features.ServiceResponse{Code: http.StatusForbidden}}
	}
	got, _ = f.call("monitoring.changes", `{"range":"1w"}`)
	has(t, got, operatortest.Release)
}

// A call is checked again when it is made, and says what is wrong with what
// it is asked.
func TestRefusals(t *testing.T) {
	f := start(t)
	for id := range f.tools {
		args := map[string]string{"monitoring.query": `{"expr":"up"}`}[id]
		if args == "" {
			args = `{}`
		}
		if _, err := f.try(features.LocalPrincipal(), id, args); err == nil || !strings.Contains(err.Error(), "may not read") {
			t.Errorf("%s answers another tenant's person: %v", id, err)
		}
	}
	for args, want := range map[string]string{
		`{"expr":"up","from":"yesterday"}`:                          "write it as",
		`{"expr":"up","timeZone":"CT"}`:                             "not a time zone",
		`{"expr":"up","from":"2026-01-02 10:00","to":"2026-01-01"}`: "not a stretch of time",
	} {
		if _, err := f.try(root, "monitoring.query", args); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", args, err)
		}
	}
}

// The graphs resolve with no problems; the mode is for operators and every
// tool its graphs name is there and only reads.
func TestGraphs(t *testing.T) {
	f := start(t)
	reg := extensions.NewRegistry()
	reg.Declare(tools.Tools, tools.Sources)
	cognitionnodes.Contribute(reg)
	conversationnodes.Contribute(reg)
	livenodes.Contribute(reg, func() livenodes.Deps { return livenodes.Deps{} })
	jobsnodes.Contribute(reg, func() jobsnodes.Deps { return jobsnodes.Deps{} })
	toolsnodes.Contribute(reg, func() toolsnodes.Deps { return toolsnodes.Deps{Registry: reg} })
	operator.Contribute(reg, func() operator.Deps { return operator.Deps{} })
	catalog := cognition.CatalogOf(reg)
	for _, file := range []string{"operatorMode.json", operator.ExplainerGraph + ".json", operator.ExplainGraph + ".json"} {
		g := operator.Graph(file)
		if res := catalog.Resolve(g); len(res.Problems) > 0 {
			t.Errorf("%s: %+v", file, res.Problems)
		}
		for _, n := range g.Nodes {
			if n.ID != "toolList" && n.ID != "include" {
				continue
			}
			var c struct{ Expr string }
			var names []string
			if json.Unmarshal(n.Config, &c) != nil || json.Unmarshal([]byte(c.Expr), &names) != nil || len(names) < len(f.tools) {
				t.Fatalf("%s: tools %s", file, n.Config)
			}
			for _, name := range names {
				if _, ok := f.tools[name]; !ok && name != "time.now" {
					t.Errorf("%s names %s, which is not there", file, name)
				}
			}
		}
	}
	for _, m := range conversation.Modes.All(reg) {
		if m.ID == operator.ModeID && (m.Needs != "infra.read" || m.Purpose == "") {
			t.Errorf("the mode is not the operators' alone: %+v", m)
		}
	}
}
