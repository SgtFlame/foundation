package embeddto

import (
	"github.com/SgtFlame/foundation/backend/features/ai/services/embedservice"
	"github.com/SgtFlame/foundation/backend/features/rest"
)

type RankMatch struct {
	ID    string  `json:"id"`
	Score float64 `json:"score"`
}

type RankResponse struct {
	rest.Status
	Matches []RankMatch `json:"matches,omitempty"`
}

// RankResponseFrom converts the service's RankResponse; its code is carried
// by the HTTP status rather than the body.
func RankResponseFrom(resp embedservice.RankResponse) RankResponse {
	matches := make([]RankMatch, len(resp.Matches))
	for i, m := range resp.Matches {
		matches[i] = RankMatch(m)
	}
	return RankResponse{Status: rest.StatusFrom(resp.Common), Matches: matches}
}
