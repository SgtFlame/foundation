package conversationdto

import (
	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/conversation/services/conversationservice"
	"github.com/SgtFlame/foundation/backend/features/rest"
)

// RenameRequest names a conversation (forge 15m).
type RenameRequest struct {
	ConversationID uint64 `json:"conversationId,string"`
	Title          string `json:"title"`
}

// ToArgs converts the request to the service's RenameArgs.
func (r RenameRequest) ToArgs(args features.ServiceArgs) conversationservice.RenameArgs {
	return conversationservice.RenameArgs{ServiceArgs: args, ConversationID: r.ConversationID, Title: r.Title}
}

type RenameResponse struct {
	rest.Status
	Conversation *Conversation `json:"conversation,omitempty"`
}

// RenameResponseFrom converts the service's RenameResponse.
func RenameResponseFrom(resp conversationservice.RenameResponse) RenameResponse {
	out := RenameResponse{Status: rest.StatusFrom(resp.Common)}
	if resp.Conversation.ID != 0 {
		c := ConversationFrom(resp.Conversation)
		out.Conversation = &c
	}
	return out
}
