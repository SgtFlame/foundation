package conversationdto

import (
	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/conversation/services/conversationservice"
)

type DebugRoundRequest struct {
	RoundID uint64 `json:"roundId,string"`
}

// ToArgs converts the request to the service's DebugRoundArgs.
func (r DebugRoundRequest) ToArgs(args features.ServiceArgs) conversationservice.DebugRoundArgs {
	return conversationservice.DebugRoundArgs{ServiceArgs: args, RoundID: r.RoundID}
}
