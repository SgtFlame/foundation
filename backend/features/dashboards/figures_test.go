package dashboards

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/dashboards/chart"
	"github.com/SgtFlame/foundation/backend/features/logging"
	"github.com/SgtFlame/foundation/backend/features/monitoring/figures"
)

// measured is a store in which nine machines answer, the first only since
// half of the window; it counts what it is asked.
func measured(t *testing.T, asked *int) figures.Deps {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		*asked++
		result := []any{}
		if strings.Contains(r.Form.Get("query"), "axiom_used") {
			num := func(k string) int64 {
				n, _ := strconv.ParseInt(strings.TrimSuffix(r.Form.Get(k), "s"), 10, 64)
				return n
			}
			from, to, step := num("start"), num("end"), num("step")
			for m := range 9 {
				values := []any{}
				for at := from; at <= to; at += step {
					if m == 0 && at < (from+to)/2 {
						continue
					}
					values = append(values, []any{at, strconv.Itoa((9 - m) * 1000000)})
				}
				result = append(result, map[string]any{"metric": map[string]string{"machine": "m" + strconv.Itoa(m)}, "values": values})
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "success", "data": map[string]any{"resultType": "matrix", "result": result}})
	}))
	t.Cleanup(srv.Close)
	return figures.Deps{Store: figures.NewStore(logging.Target{URL: srv.URL})}
}

func TestReadFigures(t *testing.T) {
	asked := 0
	d := measured(t, &asked)
	now := time.Date(2026, 12, 23, 5, 0, 0, 0, time.UTC)
	q := Figures{Expr: "axiom_used", Legend: "{machine}", Unit: figures.Bytes}
	as := func(p features.Principal) features.ServiceArgs {
		return features.ServiceArgs{Ctx: context.Background(), Principal: p}
	}
	// Another tenant's people never do, whatever they hold there, and
	// nothing is read for them
	for _, p := range []features.Principal{
		{Kind: features.PrincipalUser, UserID: 7, TenantID: 1},
		features.ServicePrincipal(1),
		{Kind: features.PrincipalAnonymous, TenantID: features.RootTenantID},
	} {
		if s, err := ReadFigures(as(p), d, q, Filters{}, now); err == nil || !strings.Contains(err.Error(), "may not see") || len(s.Series) > 0 || asked > 0 {
			t.Fatalf("%v was shown %v (%v), %d asked", p, s.Series, err, asked)
		}
	}
	root := as(features.Principal{Kind: features.PrincipalUser, UserID: 7, TenantID: features.RootTenantID})
	s, err := ReadFigures(root, d, q, Filters{Range: "last7", Zone: "America/Chicago"}, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Series) != 9 || s.To > now.Unix() || s.To-s.From < 6*86400 || !s.Next.After(now.Add(-time.Second)) {
		t.Fatalf("%d lines from %d to %d, again at %v", len(s.Series), s.From, s.To, s.Next)
	}
	// A report draws the highest seven, in few points, and leaves out what
	// was not measured
	if len(s.Measures) != reportLines || len(s.Groups) != reportPoints {
		t.Fatalf("a report gets %d lines of %d points", len(s.Measures), len(s.Groups))
	}
	first := s.Groups[0].(map[string]any)["values"].(map[string]any)
	last := s.Groups[reportPoints-1].(map[string]any)["values"].(map[string]any)
	if _, there := first["line0"]; there || last["line0"] != 9e6 || first["line1"] != 8e6 {
		t.Fatalf("from %v to %v", first, last)
	}
	c, err := chart.FromJSON("line", "Memory", s.Groups, map[string]any{"measures": s.Measures, "format": q.Unit})
	if err != nil || len(c.Series) != reportLines || c.Series[0].Label != "m0" || len(c.Series[0].Gaps) < 25 {
		t.Fatalf("%v: %+v", err, c.Series)
	}
	if svg := string(chart.SVG(c)); !strings.Contains(svg, "MB") || strings.Contains(svg, "NaN") {
		t.Fatal(svg)
	}
	// A range that is over is read once
	if s, err := ReadFigures(root, d, q, Filters{Range: "lastMonth"}, now); err != nil || !s.Next.IsZero() || time.Unix(s.To, 0).After(now.AddDate(0, 0, -20)) {
		t.Fatalf("last month: %v, to %d, again at %v", err, s.To, s.Next)
	}
	if _, err := ReadFigures(root, d, Figures{}, Filters{}, now); err == nil {
		t.Fatal("a widget that asks nothing was read")
	}
}
