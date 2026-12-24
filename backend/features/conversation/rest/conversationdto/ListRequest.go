package conversationdto

import (
	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/conversation/services/conversationservice"
	"github.com/SgtFlame/foundation/backend/features/index/rest/indexdto"
)

type ListRequest struct {
	Before uint64         `json:"before,string,omitempty"` // only conversations after this one in the list
	Limit  int            `json:"limit,omitempty"`         // 5 by default, at most 50
	IDs    indexdto.TSIDs `json:"ids,omitempty"`           // only these conversations
	// Workspace lists one of the caller's workspaces' conversations (forge
	// 16d); empty is Default, unless ids are given
	Workspace string `json:"workspace,omitempty"`
	// Forge 15m: every workspace's, and only those holding this text
	AllWorkspaces bool   `json:"allWorkspaces,omitempty"`
	Search        string `json:"search,omitempty"`
	Deleted       bool   `json:"deleted,omitempty"` // the deleted ones instead (forge 15n)
}

// ToArgs converts the request to the service's ListArgs.
func (r ListRequest) ToArgs(args features.ServiceArgs) conversationservice.ListArgs {
	return conversationservice.ListArgs{ServiceArgs: args, Before: r.Before, Limit: r.Limit, IDs: r.IDs, Workspace: r.Workspace, AllWorkspaces: r.AllWorkspaces, Search: r.Search, Deleted: r.Deleted}
}
