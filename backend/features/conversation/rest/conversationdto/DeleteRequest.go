package conversationdto

import (
	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/conversation/services/conversationservice"
	"github.com/SgtFlame/foundation/backend/features/rest"
)

// DeleteRequest deletes a conversation (forge 15n).
type DeleteRequest struct {
	ConversationID uint64 `json:"conversationId,string"`
	Forever        bool   `json:"forever,omitempty"` // at once, and never to be restored
}

// ToArgs converts the request to the service's DeleteArgs.
func (r DeleteRequest) ToArgs(args features.ServiceArgs) conversationservice.DeleteArgs {
	return conversationservice.DeleteArgs{ServiceArgs: args, ConversationID: r.ConversationID, Forever: r.Forever}
}

type DeleteResponse struct {
	rest.Status
}

// DeleteResponseFrom converts the service's DeleteResponse.
func DeleteResponseFrom(resp conversationservice.DeleteResponse) DeleteResponse {
	return DeleteResponse{Status: rest.StatusFrom(resp.Common)}
}
