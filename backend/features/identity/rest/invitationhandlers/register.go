// Package invitationhandlers is inviting people over REST (forge 88g).
package invitationhandlers

import (
	"github.com/SgtFlame/foundation/backend/features/identity/services/invitationservice"
	"github.com/gin-gonic/gin"
)

type InvitationHandler struct {
	service invitationservice.Service
}

// Register maps what administrators do.
func (h *InvitationHandler) Register(router gin.IRouter, service invitationservice.Service) {
	h.service = service

	group := router.Group("/identity/invitations")

	group.POST("/options", h.Options)
	group.POST("/create", h.Create)
	group.POST("/list", h.List)
	group.POST("/link", h.Link)
	group.POST("/send", h.Send)
	group.POST("/retry", h.Retry)
	group.POST("/cancel", h.Cancel)
}

// RegisterPublic maps what the invited person does, signed out: router is
// the group outside rest.RequireUser.
func (h *InvitationHandler) RegisterPublic(router gin.IRouter, service invitationservice.Service) {
	h.service = service

	group := router.Group("/identity/invitation")

	group.POST("/look", h.Look)
	group.POST("/accept", h.Accept)
}
