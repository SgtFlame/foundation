package conversationhandlers

import (
	"github.com/SgtFlame/foundation/backend/features/conversation/rest/conversationdto"
	"github.com/SgtFlame/foundation/backend/features/rest"
	"github.com/gin-gonic/gin"
)

// DebugRound handles POST /api/v1/conversation/round/debug.
func (ch *ConversationHandler) DebugRound(c *gin.Context) {
	var req conversationdto.DebugRoundRequest
	args, ok := rest.Bind(c, &req)
	if !ok {
		return
	}

	resp := ch.service.DebugRound(req.ToArgs(args))
	c.JSON(int(resp.Common.Code), conversationdto.DebugRoundResponseFrom(resp))
}
