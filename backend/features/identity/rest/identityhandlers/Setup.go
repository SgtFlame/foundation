package identityhandlers

import (
	"github.com/SgtFlame/foundation/backend/features/identity/rest/identitydto"
	"github.com/SgtFlame/foundation/backend/features/rest"
	"github.com/gin-gonic/gin"
)

// Setup handles POST /api/v1/identity/setup; on a guest host it answers
// 403 wrong_host (forge 68b-1).
func (ih *IdentityHandler) Setup(c *gin.Context) {
	if refusedOnGuestHost(c) {
		return
	}
	var req identitydto.SetupRequest
	args, ok := rest.Bind(c, &req)
	if !ok {
		return
	}

	resp := ih.service.Setup(req.ToArgs(args))
	if resp.Common.Code >= 300 {
		c.JSON(int(resp.Common.Code), identitydto.SessionResponseFrom(resp.Common, resp.Session, nil))
		return
	}
	setSession(c, resp.Session)
	account := identitydto.AccountFrom(resp.Account)
	c.JSON(int(resp.Common.Code), identitydto.SessionResponseFrom(resp.Common, resp.Session, &account))
}
