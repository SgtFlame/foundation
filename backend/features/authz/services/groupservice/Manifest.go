package groupservice

import "github.com/SgtFlame/foundation/backend/features/services"

// Manifest is the service's declaration (forge 21f-1).
var Manifest = services.Manifest{
	Owns: []string{"application DB: tenant_groups, group_roles, group_members, group_accesses"},
}
