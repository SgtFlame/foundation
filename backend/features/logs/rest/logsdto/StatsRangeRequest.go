package logsdto

import (
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/logs/services/logsservice"
)

type StatsRangeRequest struct {
	Range
	Query  string `json:"query"`            // ends in a stats pipe
	StepMs int64  `json:"stepMs,omitempty"` // a 60th of the range when omitted
}

// ToArgs converts the request to the service's StatsRangeArgs.
func (r StatsRangeRequest) ToArgs(args features.ServiceArgs) logsservice.StatsRangeArgs {
	return logsservice.StatsRangeArgs{ServiceArgs: args, Range: r.toRange(), Query: r.Query, Step: time.Duration(r.StepMs) * time.Millisecond}
}
