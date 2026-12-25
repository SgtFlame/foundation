// Package grouphandlers is a tenant's groups over REST, and their lists as
// live queries (forge 88c).
package grouphandlers

import (
	"github.com/SgtFlame/foundation/backend/features/authz/rest/groupdto"
	"github.com/SgtFlame/foundation/backend/features/authz/services/groupservice"
	"github.com/SgtFlame/foundation/backend/features/rest"
	"github.com/gin-gonic/gin"
)

type GroupHandler struct {
	service groupservice.Service
}

func (h *GroupHandler) Register(router gin.IRouter, service groupservice.Service) {
	h.service = service

	group := router.Group("/authz/groups")

	group.POST("/list", h.List)
	group.POST("/save", h.Save)
	group.POST("/delete", h.Delete)
	group.POST("/members", h.Members)
	group.POST("/set-members", h.SetMembers)
	group.POST("/set-access", h.SetAccess)
	group.POST("/choices", h.Choices)
	group.POST("/person", h.Person)
}

// List handles POST /api/v1/authz/groups/list.
func (h *GroupHandler) List(c *gin.Context) {
	var req groupdto.TenantRequest
	args, ok := rest.Bind(c, &req)
	if !ok {
		return
	}
	resp := h.service.List(groupservice.ListArgs{ServiceArgs: args, TenantID: req.TenantID})
	c.JSON(int(resp.Common.Code), groupdto.ListResponse{Status: rest.StatusFrom(resp.Common), Groups: groupdto.GroupsFrom(resp.Groups)})
}

// Save handles POST /api/v1/authz/groups/save.
func (h *GroupHandler) Save(c *gin.Context) {
	var req groupdto.SaveRequest
	args, ok := rest.Bind(c, &req)
	if !ok {
		return
	}
	a := groupservice.SaveArgs{ServiceArgs: args, TenantID: req.TenantID, GroupID: req.GroupID, Name: req.Name, Description: req.Description, Join: req.Join, Revision: req.Revision,
		Clone: req.Clone, ClonePeople: req.ClonePeople}
	for _, r := range req.Roles {
		a.Roles = append(a.Roles, groupservice.Role{ID: r.ID, Name: r.Name, From: r.From})
	}
	resp := h.service.Save(a)
	c.JSON(int(resp.Common.Code), groupdto.SaveResponse{Status: rest.StatusFrom(resp.Common), Group: groupdto.GroupFrom(resp.Group)})
}

// Delete handles POST /api/v1/authz/groups/delete.
func (h *GroupHandler) Delete(c *gin.Context) {
	var req groupdto.TenantRequest
	args, ok := rest.Bind(c, &req)
	if !ok {
		return
	}
	resp := h.service.Delete(groupservice.DeleteArgs{ServiceArgs: args, TenantID: req.TenantID, GroupID: req.GroupID})
	c.JSON(int(resp.Common.Code), rest.StatusFrom(resp.Common))
}

// Members handles POST /api/v1/authz/groups/members.
func (h *GroupHandler) Members(c *gin.Context) {
	var req groupdto.TenantRequest
	args, ok := rest.Bind(c, &req)
	if !ok {
		return
	}
	resp := h.service.Members(groupservice.MembersArgs{ServiceArgs: args, TenantID: req.TenantID, GroupID: req.GroupID})
	c.JSON(int(resp.Common.Code), groupdto.MembersResponse{Status: rest.StatusFrom(resp.Common), Members: groupdto.MembersFrom(resp.Members)})
}

// SetMembers handles POST /api/v1/authz/groups/set-members.
func (h *GroupHandler) SetMembers(c *gin.Context) {
	var req groupdto.SetMembersRequest
	args, ok := rest.Bind(c, &req)
	if !ok {
		return
	}
	a := groupservice.SetMembersArgs{ServiceArgs: args, TenantID: req.TenantID, GroupID: req.GroupID}
	for _, m := range req.Members {
		a.Members = append(a.Members, groupservice.Member{UserID: m.UserID, AgentID: m.AgentID, RoleID: m.RoleID})
	}
	resp := h.service.SetMembers(a)
	c.JSON(int(resp.Common.Code), rest.StatusFrom(resp.Common))
}

// SetAccess handles POST /api/v1/authz/groups/set-access.
func (h *GroupHandler) SetAccess(c *gin.Context) {
	var req groupdto.SetAccessRequest
	args, ok := rest.Bind(c, &req)
	if !ok {
		return
	}
	a := groupservice.SetAccessArgs{ServiceArgs: args, TenantID: req.TenantID, GroupID: req.GroupID}
	for _, x := range req.Access {
		a.Access = append(a.Access, groupservice.Access(x))
	}
	resp := h.service.SetAccess(a)
	c.JSON(int(resp.Common.Code), rest.StatusFrom(resp.Common))
}

// Choices handles POST /api/v1/authz/groups/choices.
func (h *GroupHandler) Choices(c *gin.Context) {
	var req groupdto.TenantRequest
	args, ok := rest.Bind(c, &req)
	if !ok {
		return
	}
	resp := h.service.Choices(groupservice.ChoicesArgs{ServiceArgs: args, TenantID: req.TenantID})
	c.JSON(int(resp.Common.Code), groupdto.ChoicesResponse{Status: rest.StatusFrom(resp.Common), Choices: groupdto.ChoicesFrom(resp.Choices)})
}

// Person handles POST /api/v1/authz/groups/person.
func (h *GroupHandler) Person(c *gin.Context) {
	var req groupdto.TenantRequest
	args, ok := rest.Bind(c, &req)
	if !ok {
		return
	}
	resp := h.service.Person(groupservice.PersonArgs{ServiceArgs: args, TenantID: req.TenantID, UserID: req.UserID, AgentID: req.AgentID})
	c.JSON(int(resp.Common.Code), groupdto.PersonResponse{Status: rest.StatusFrom(resp.Common), Groups: groupdto.InGroupsFrom(resp.Groups), Holds: groupdto.HoldsFrom(resp.Holds)})
}
