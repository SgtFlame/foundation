package volumehandlers

import (
	"github.com/SgtFlame/foundation/backend/features/kb/rest/volumedto"
	"github.com/SgtFlame/foundation/backend/features/rest"
	"github.com/gin-gonic/gin"
)

// Deploy handles POST /api/v1/kb/volumes/deploy (forge 170j-6).
func (vh *VolumeHandler) Deploy(c *gin.Context) {
	var req volumedto.DeployRequest
	args, ok := rest.Bind(c, &req)
	if !ok {
		return
	}

	resp := vh.service.Deploy(req.ToArgs(args))
	c.JSON(int(resp.Common.Code), volumedto.DeployResponseFrom(resp))
}
