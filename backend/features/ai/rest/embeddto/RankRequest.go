package embeddto

import (
	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/ai/services/embedservice"
)

type RankItem struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

type RankRequest struct {
	Query string     `json:"query"`
	Items []RankItem `json:"items"`
	Limit int        `json:"limit,omitempty"`
}

// ToArgs converts the request to the service's RankArgs.
func (r RankRequest) ToArgs(args features.ServiceArgs) embedservice.RankArgs {
	items := make([]embedservice.RankItem, len(r.Items))
	for i, it := range r.Items {
		items[i] = embedservice.RankItem(it)
	}
	return embedservice.RankArgs{ServiceArgs: args, Query: r.Query, Items: items, Limit: r.Limit}
}
