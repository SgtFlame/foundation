package conversationdto

import (
	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/conversation/services/conversationservice"
	"github.com/SgtFlame/foundation/backend/features/rest"
)

// RestoreRequest brings a deleted conversation back (forge 15n).
type RestoreRequest struct {
	ConversationID uint64 `json:"conversationId,string"`
}

// ToArgs converts the request to the service's RestoreArgs.
func (r RestoreRequest) ToArgs(args features.ServiceArgs) conversationservice.RestoreArgs {
	return conversationservice.RestoreArgs{ServiceArgs: args, ConversationID: r.ConversationID}
}

type RestoreResponse struct {
	rest.Status
	Conversation *Conversation `json:"conversation,omitempty"`
}

// RestoreResponseFrom converts the service's RestoreResponse.
func RestoreResponseFrom(resp conversationservice.RestoreResponse) RestoreResponse {
	out := RestoreResponse{Status: rest.StatusFrom(resp.Common)}
	if resp.Conversation.ID != 0 {
		c := ConversationFrom(resp.Conversation)
		out.Conversation = &c
	}
	return out
}
