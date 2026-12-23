package impl

import (
	"encoding/json"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/logs/services/logsservice"
)

// StatsRange reads a query ending in stats once per step, for a chart.
func (s *service) StatsRange(args logsservice.StatsRangeArgs) logsservice.StatsRangeResponse {
	p, f := params(args.ServiceArgs, args.Query, &args.Range)
	if f != nil {
		return logsservice.StatsRangeResponse{Common: *f.resp}
	}
	start, end, _ := resolve(args.Range)
	step := args.Step
	if step <= 0 {
		step = end.Sub(start) / 60
	}
	step = max(step, time.Second).Truncate(time.Second)
	if end.Sub(start)/step > logsservice.MaxStatsPoints {
		err := log.Code("bad_step").Errorf("a step of %s makes more than %d points: take a longer one", step, logsservice.MaxStatsPoints)
		return logsservice.StatsRangeResponse{Common: *args.Fail(http.StatusBadRequest, err)}
	}
	p.Set("step", strconv.Itoa(int(step.Seconds()))+"s")

	var body struct {
		Data struct {
			Result []struct {
				Metric map[string]string    `json:"metric"`
				Values [][2]json.RawMessage `json:"values"`
			} `json:"result"`
		} `json:"data"`
	}
	if f := s.decode(args.ServiceArgs, "/select/logsql/stats_query_range", p, &body); f != nil {
		return logsservice.StatsRangeResponse{Common: *f.resp, QueryError: f.queryError}
	}
	resp := logsservice.StatsRangeResponse{Common: features.OK(), Step: step}
	for _, r := range body.Data.Result {
		if len(resp.Series) == logsservice.MaxStatsSeries {
			break
		}
		one := logsservice.StatsSeries{Name: r.Metric["__name__"], Fields: r.Metric, Points: [][2]float64{}}
		delete(one.Fields, "__name__")
		for _, v := range r.Values {
			var at float64
			var text string
			if json.Unmarshal(v[0], &at) != nil || json.Unmarshal(v[1], &text) != nil {
				continue
			}
			// A figure that is a text, such as uniq_values, cannot be drawn
			n, err := strconv.ParseFloat(text, 64)
			if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
				continue
			}
			one.Points = append(one.Points, [2]float64{at, n})
		}
		if len(one.Points) > 0 {
			if counts(args.Query) {
				one.Points = filled(one.Points, start, end, step)
			}
			resp.Series = append(resp.Series, one)
		}
	}
	return resp
}

var (
	groupings = regexp.MustCompile(`\bby\s*\([^)]*\)`)
	functions = regexp.MustCompile(`(\w+)\s*\(`)
)

// counts tells whether a query ends in counting alone. VictoriaLogs leaves
// out a step without records, and of a count that is nothing, not unknown.
func counts(query string) bool {
	i := strings.LastIndex(query, "|")
	if i < 0 {
		return false
	}
	found := functions.FindAllStringSubmatch(groupings.ReplaceAllString(query[i:], " "), -1)
	for _, f := range found {
		if f[1] != "count" && f[1] != "count_uniq" {
			return false
		}
	}
	return len(found) > 0
}

// filled gives a line of counts a 0 for each step it has no figure of.
func filled(points [][2]float64, start, end time.Time, step time.Duration) [][2]float64 {
	every := step.Seconds()
	at := points[0][0]
	at -= math.Floor((at-float64(start.Unix()))/every) * every
	out := make([][2]float64, 0, int(end.Sub(start)/step)+1)
	for ; at < float64(end.Unix()); at += every {
		if len(points) > 0 && points[0][0] <= at {
			out = append(out, points[0])
			points = points[1:]
			continue
		}
		out = append(out, [2]float64{at, 0})
	}
	return append(out, points...)
}
