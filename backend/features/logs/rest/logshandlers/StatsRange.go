package logshandlers

import (
	"github.com/SgtFlame/foundation/backend/features/logs/rest/logsdto"
	"github.com/SgtFlame/foundation/backend/features/rest"
	"github.com/gin-gonic/gin"
)

// StatsRange handles POST /api/v1/logs/stats-range.
func (lh *LogsHandler) StatsRange(c *gin.Context) {
	var req logsdto.StatsRangeRequest
	args, ok := rest.Bind(c, &req)
	if !ok {
		return
	}

	resp := lh.service.StatsRange(req.ToArgs(args))
	c.JSON(int(resp.Common.Code), logsdto.StatsRangeResponseFrom(resp))
}
