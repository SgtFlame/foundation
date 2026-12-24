package conversationhandlers

import (
	"github.com/SgtFlame/foundation/backend/features/conversation/rest/conversationdto"
	"github.com/SgtFlame/foundation/backend/features/rest"
	"github.com/gin-gonic/gin"
)

// Restore handles POST /api/v1/conversation/restore (forge 15n).
func (ch *ConversationHandler) Restore(c *gin.Context) {
	var req conversationdto.RestoreRequest
	args, ok := rest.Bind(c, &req)
	if !ok {
		return
	}

	resp := ch.service.Restore(req.ToArgs(args))
	c.JSON(int(resp.Common.Code), conversationdto.RestoreResponseFrom(resp))
}
