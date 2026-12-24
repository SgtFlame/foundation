package conversationdto

import (
	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/conversation"
	"github.com/SgtFlame/foundation/backend/features/conversation/services/conversationservice"
	"github.com/SgtFlame/foundation/backend/features/rest"
)

// BranchRequest starts a conversation from a round (forge 15m).
type BranchRequest struct {
	RoundID   uint64 `json:"roundId,string"`
	Workspace string `json:"workspace,omitempty"` // the one the branch belongs to; the caller's Default when empty
}

// ToArgs converts the request to the service's BranchArgs.
func (r BranchRequest) ToArgs(args features.ServiceArgs) conversationservice.BranchArgs {
	return conversationservice.BranchArgs{ServiceArgs: args, RoundID: r.RoundID, Workspace: r.Workspace}
}

type BranchResponse struct {
	rest.Status
	Conversation *Conversation `json:"conversation,omitempty"` // the new conversation, with what it was branched from
}

// BranchResponseFrom converts the service's BranchResponse.
func BranchResponseFrom(resp conversationservice.BranchResponse) BranchResponse {
	out := BranchResponse{Status: rest.StatusFrom(resp.Common)}
	if resp.Conversation.ID != 0 {
		c := ConversationFrom(resp.Conversation).WithPlaces(resp.Places).
			WithSource(resp.Conversation, map[uint64]conversation.Conversation{resp.Source.ID: resp.Source})
		out.Conversation = &c
	}
	return out
}
