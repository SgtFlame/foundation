package logsdto

import (
	"github.com/SgtFlame/foundation/backend/features/logs/services/logsservice"
	"github.com/SgtFlame/foundation/backend/features/rest"
)

type StatsRangeResponse struct {
	rest.Status
	QueryError *QueryError   `json:"queryError,omitempty"`
	StepMs     int64         `json:"stepMs"`
	Series     []StatsSeries `json:"series"`
}

type StatsSeries struct {
	Name   string            `json:"name"`
	Fields map[string]string `json:"fields"`
	Points [][2]float64      `json:"points"`
}

func StatsRangeResponseFrom(resp logsservice.StatsRangeResponse) StatsRangeResponse {
	out := StatsRangeResponse{Status: rest.StatusFrom(resp.Common), QueryError: QueryErrorFrom(resp.QueryError), StepMs: resp.Step.Milliseconds(), Series: []StatsSeries{}}
	for _, s := range resp.Series {
		out.Series = append(out.Series, StatsSeries{Name: s.Name, Fields: s.Fields, Points: s.Points})
	}
	return out
}
