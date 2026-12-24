package conversationhandlers

import (
	"github.com/SgtFlame/foundation/backend/features/conversation/rest/conversationdto"
	"github.com/SgtFlame/foundation/backend/features/rest"
	"github.com/gin-gonic/gin"
)

// Branch handles POST /api/v1/conversation/branch (forge 15m).
func (ch *ConversationHandler) Branch(c *gin.Context) {
	var req conversationdto.BranchRequest
	args, ok := rest.Bind(c, &req)
	if !ok {
		return
	}

	resp := ch.service.Branch(req.ToArgs(args))
	c.JSON(int(resp.Common.Code), conversationdto.BranchResponseFrom(resp))
}
