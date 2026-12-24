package conversationdto

import (
	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/cognition"
	"github.com/SgtFlame/foundation/backend/features/cognition/rest/cognitiondto"
	"github.com/SgtFlame/foundation/backend/features/conversation/services/conversationservice"
	"github.com/SgtFlame/foundation/backend/features/rest"
	"github.com/SgtFlame/foundation/backend/features/usage/rest/usagedto"
	"github.com/SgtFlame/foundation/backend/features/usage/services/usageservice"
)

// ModelCall is one call to a model the round made, with its text while
// Debug capture keeps it.
type ModelCall struct {
	usagedto.UsageRecord
	Capture *usagedto.CaptureResponse `json:"capture,omitempty"`
}

// DebugRun is one of the round's runs with its steps.
type DebugRun struct {
	cognitiondto.Run
	Trace []cognitiondto.Step `json:"trace,omitempty"`
}

type DebugRoundResponse struct {
	rest.Status
	Round *Round      `json:"round,omitempty"` // with its tool calls
	Calls []ModelCall `json:"calls,omitempty"` // oldest first
	Runs  []DebugRun  `json:"runs,omitempty"`  // oldest first
}

// DebugRoundResponseFrom converts the service's DebugRoundResponse.
func DebugRoundResponseFrom(resp conversationservice.DebugRoundResponse) DebugRoundResponse {
	out := DebugRoundResponse{Status: rest.StatusFrom(resp.Common)}
	if resp.Round.ID == 0 {
		return out
	}
	round := RoundFrom(resp.Round)
	for _, c := range resp.ToolCalls {
		round.ToolCalls = append(round.ToolCalls, ToolCallFrom(c))
	}
	out.Round = &round
	for _, c := range resp.Calls {
		call := ModelCall{UsageRecord: usagedto.UsageRecordFrom(c.Record)}
		if c.Capture != nil {
			captured := usagedto.CaptureResponseFrom(usageservice.CaptureResponse{Common: features.OK(), Capture: *c.Capture})
			call.Capture = &captured
		}
		out.Calls = append(out.Calls, call)
	}
	steps := map[uint64][]cognition.Step{}
	for _, s := range resp.Steps {
		steps[s.RunID] = append(steps[s.RunID], s)
	}
	for _, r := range resp.Runs {
		out.Runs = append(out.Runs, DebugRun{Run: cognitiondto.RunFrom(r), Trace: cognitiondto.StepsFrom(steps[r.ID])})
	}
	return out
}
