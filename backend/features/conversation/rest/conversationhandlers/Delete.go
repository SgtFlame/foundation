package conversationhandlers

import (
	"github.com/SgtFlame/foundation/backend/features/conversation/rest/conversationdto"
	"github.com/SgtFlame/foundation/backend/features/rest"
	"github.com/gin-gonic/gin"
)

// Delete handles POST /api/v1/conversation/delete (forge 15n).
func (ch *ConversationHandler) Delete(c *gin.Context) {
	var req conversationdto.DeleteRequest
	args, ok := rest.Bind(c, &req)
	if !ok {
		return
	}

	resp := ch.service.Delete(req.ToArgs(args))
	c.JSON(int(resp.Common.Code), conversationdto.DeleteResponseFrom(resp))
}
