package conversationhandlers

import (
	"github.com/SgtFlame/foundation/backend/features/conversation/rest/conversationdto"
	"github.com/SgtFlame/foundation/backend/features/rest"
	"github.com/gin-gonic/gin"
)

// Rename handles POST /api/v1/conversation/rename (forge 15m).
func (ch *ConversationHandler) Rename(c *gin.Context) {
	var req conversationdto.RenameRequest
	args, ok := rest.Bind(c, &req)
	if !ok {
		return
	}

	resp := ch.service.Rename(req.ToArgs(args))
	c.JSON(int(resp.Common.Code), conversationdto.RenameResponseFrom(resp))
}
