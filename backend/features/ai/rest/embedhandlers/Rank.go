package embedhandlers

import (
	"github.com/SgtFlame/foundation/backend/features/ai/rest/embeddto"
	"github.com/SgtFlame/foundation/backend/features/rest"
	"github.com/gin-gonic/gin"
)

// Rank handles POST /api/v1/ai/embed/rank.
func (eh *EmbedHandler) Rank(c *gin.Context) {
	var req embeddto.RankRequest
	args, ok := rest.Bind(c, &req)
	if !ok {
		return
	}

	resp := eh.service.Rank(req.ToArgs(args))
	c.JSON(int(resp.Common.Code), embeddto.RankResponseFrom(resp))
}
