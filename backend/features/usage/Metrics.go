package usage

import (
	"context"
	"net/http"
	"time"

	"github.com/SgtFlame/foundation/backend/features/metrics"
)

// Calls that cost money (forge 72b-2): the same ones, with the same
// prices, as the usage records, whose sums are what is billed.
var (
	calls     = metrics.Operation("axiom_model", "Calls to AI models and to other services paid by the call", "model")
	firstWord = metrics.Histogram("axiom_model_first_word_seconds", "How long AI models took to begin their answer.", "model")
	tokenSums = metrics.Counter("axiom_model_tokens_total", "Tokens AI models read and wrote (type: input, cached, output, thinking, embed; cached ones are among the input).", "model", "type")
	costs     = metrics.Counter("axiom_model_cost_usd_total", "What calls to AI models cost, in dollars, by the price list.", "model")
	purposes  = metrics.Counter("axiom_model_feature_cost_usd_total", "What calls to AI models cost, in dollars, by what they were for.", "feature")
	tenants   = metrics.Counter("axiom_model_tenant_cost_usd_total", "What calls to AI models cost, in dollars, by tenant.", "tenant")
)

func measure(ctx context.Context, rec Record) {
	outcome := "ok"
	switch rec.Status {
	case http.StatusOK, 0:
	case http.StatusTooManyRequests, http.StatusServiceUnavailable:
		outcome = "busy"
	case 499:
		outcome = "stopped"
	default:
		outcome = "failed"
	}
	took := time.Duration(rec.LatencyMs) * time.Millisecond
	calls.Took(took, rec.TenantID, outcome, rec.ModelName)
	metrics.Note(ctx, metrics.KindModel, rec.ModelName, time.Now().Add(-took), outcome)
	for _, t := range []struct {
		kind string
		n    int
	}{{"input", rec.InputTokens}, {"cached", rec.CachedTokens}, {"output", rec.OutputTokens}, {"thinking", rec.ThinkingTokens}, {"embed", rec.EmbedTokens}} {
		if t.n > 0 {
			tokenSums.Add(float64(t.n), rec.ModelName, t.kind)
		}
	}
	if rec.CostMicros > 0 && rec.Currency == "USD" {
		usd := float64(rec.CostMicros) / 1e6
		costs.Add(usd, rec.ModelName)
		purposes.Add(usd, rec.Feature)
		tenants.Add(usd, metrics.Tenant(rec.TenantID))
	}
}
