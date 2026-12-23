package vitals

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/live"
	"github.com/SgtFlame/foundation/backend/features/metrics/metricstest"
)

// reporter calls monitoring.vitals as a person of tenant 77 on connection.
func reporter(t *testing.T, now *time.Time) func(p features.Principal, connection, args string) uint16 {
	reg := extensions.NewRegistry()
	Contribute(reg, Deps{App: func(id string) bool { return id == "mail" }, Now: func() time.Time { return *now }})
	call := live.Calls.All(reg)[0]
	return func(p features.Principal, connection, args string) uint16 {
		t.Helper()
		if fail := call.Run(live.CallRun{ServiceArgs: features.ServiceArgs{Ctx: context.Background(), Principal: p},
			Args: json.RawMessage(args), Connection: connection}); fail != nil {
			return fail.Code
		}
		return 200
	}
}

var person = features.Principal{Kind: features.PrincipalUser, UserID: 9, TenantID: 77}

func TestReport(t *testing.T) {
	now := time.Now()
	report := reporter(t, &now)
	before := metricstest.Read(t)
	if code := report(person, "a", `{"tenant":"5","rows":[
		{"what":"click","app":"mail","on":"phone","tenant":"5","times":{"21":3}},
		{"what":"click","app":"mail","on":"desktop","times":{"5":1}},
		{"what":"break","app":"workbench","on":"phone","count":2}]}`); code != 200 {
		t.Fatalf("refused with %d", code)
	}
	after := metricstest.Read(t)
	since := func(series string, want float64) {
		t.Helper()
		if got := after.Since(before, series); math.Abs(got-want) > 1e-6 {
			t.Errorf("%s grew by %v, not %v", series, got, want)
		}
	}
	since(`axiom_browser_seconds_count{operation="click",app="mail",type="phone"}`, 3)
	since(`axiom_browser_seconds_count{operation="click",app="mail",type="desktop"}`, 1)
	since(`axiom_browser_events_total{operation="break",app="workbench",type="phone"}`, 2)
	// The tenant is the principal's, whatever the report says
	since(`axiom_browser_tenant_clicks_total{tenant="77"}`, 4)
	since(`axiom_browser_tenant_clicks_total{tenant="5"}`, 0)
	since(`axiom_browser_tenant_click_seconds_total{tenant="77"}`, 3*middle(21)+middle(5))
	// Bucket 21 ends at 108 ms and begins at 87
	if m := middle(21); m < 0.087 || m > 0.108 {
		t.Errorf("bucket 21 is taken as %v s", m)
	}
}

func TestUnlistedNamesAreDropped(t *testing.T) {
	now := time.Now()
	report := reporter(t, &now)
	before := metricstest.Read(t)
	var many []string
	for range 300 {
		many = append(many, `{"what":"open","app":"nobody's","on":"phone","times":{"1":1}}`)
	}
	for _, rows := range []string{
		`{"what":"salary of Dana","app":"mail","on":"phone","times":{"21":3},"count":4}`,
		`{"what":"click","app":"secretapp","on":"phone","times":{"21":3}}`,
		`{"what":"click","app":"mail","on":"fridge","times":{"21":3}}`,
		`{"what":"click","app":"mail","on":"tablet","times":{"61":3,"-1":2,"x":1,"4":-5}}`,
		`{"what":"error","app":"mail","on":"tablet","count":-3}`,
		strings.Join(many, ","),
	} {
		now = now.Add(time.Minute)
		if code := report(person, "a", `{"rows":[`+rows+`]}`); code != 200 {
			t.Errorf("refused with %d", code)
		}
	}
	for series, v := range metricstest.Read(t) {
		if strings.HasPrefix(series, "axiom_browser_") && v != before[series] {
			t.Errorf("%s was counted", series)
		}
	}
	// However many a row says, it counts as at most a thousand
	now = now.Add(time.Minute)
	report(person, "a", `{"rows":[{"what":"open","app":"mail","on":"tablet","times":{"3":2000000000,"4":2000000000}}]}`)
	if got := metricstest.Read(t).Since(before, `axiom_browser_seconds_count{operation="open",app="mail",type="tablet"}`); got != maxCount {
		t.Errorf("%v were counted", got)
	}
}

func TestOneReportEveryHalfMinute(t *testing.T) {
	now := time.Now()
	report := reporter(t, &now)
	const row = `{"rows":[{"what":"error","app":"workbench","on":"desktop","count":1}]}`
	before := metricstest.Read(t)
	for _, step := range []struct {
		after      time.Duration
		connection string
		code       uint16
	}{{0, "a", 200}, {time.Second, "a", 429}, {0, "b", 200}, {28 * time.Second, "a", 429}, {time.Second, "a", 200}} {
		now = now.Add(step.after)
		if code := report(person, step.connection, row); code != step.code {
			t.Errorf("%s answered %d, not %d", step.connection, code, step.code)
		}
	}
	if got := metricstest.Read(t).Since(before, `axiom_browser_events_total{operation="error",app="workbench",type="desktop"}`); got != 3 {
		t.Errorf("%v errors were counted, not 3", got)
	}
	if code := report(features.AppPrincipal(77, "mail"), "c", row); code != 403 {
		t.Errorf("an app's report answered %d", code)
	}
}
