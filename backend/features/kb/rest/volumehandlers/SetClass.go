package volumehandlers

import (
	"github.com/SgtFlame/foundation/backend/features/kb/rest/volumedto"
	"github.com/SgtFlame/foundation/backend/features/rest"
	"github.com/gin-gonic/gin"
)

// SetClass handles POST /api/v1/kb/volumes/class.
func (vh *VolumeHandler) SetClass(c *gin.Context) {
	var req volumedto.SetClassRequest
	args, ok := rest.Bind(c, &req)
	if !ok {
		return
	}

	resp := vh.service.SetClass(req.ToArgs(args))
	c.JSON(int(resp.Common.Code), volumedto.SetClassResponseFrom(resp))
}
