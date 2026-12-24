package conversationhandlers

import (
	"github.com/SgtFlame/foundation/backend/features/conversation/services/conversationservice"
	"github.com/gin-gonic/gin"
)

type ConversationHandler struct {
	service conversationservice.Service
}

func (ch *ConversationHandler) Register(router gin.IRouter, service conversationservice.Service) {
	ch.service = service

	group := router.Group("/conversation")

	group.POST("/list", ch.List)
	group.POST("/rounds", ch.Rounds)
	group.POST("/round/debug", ch.DebugRound) // everything one round did (forge 15l)
	group.POST("/feedback", ch.Feedback)
	group.POST("/answer", ch.Answer)         // a waiting tool call's approval or client result
	group.POST("/mode", ch.Mode)             // switches a conversation's mode (forge 15e)
	group.POST("/workspaces", ch.Workspaces) // Move to… and Show in… (forge 16d)
	group.POST("/rename", ch.Rename)         // names a conversation (forge 15m)
	group.POST("/branch", ch.Branch)         // starts a conversation from a round (forge 15m)
	group.POST("/delete", ch.Delete)         // deletes a conversation, for good if asked (forge 15n)
	group.POST("/restore", ch.Restore)       // brings a deleted one back (forge 15n)
	group.GET("/context-providers", ch.ContextProviders)
	group.GET("/modes", ch.Modes)
}
