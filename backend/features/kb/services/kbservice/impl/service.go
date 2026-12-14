package impl

import "github.com/SgtFlame/foundation/backend/features/kb/services/kbservice"

type service struct {
	root string
}

// rootOf is the knowledge base root of the tenant whose files hold p
// (forge 68s-1): the root under which p was resolved.
func (s *service) rootOf(p string) string {
	if _, root, ok := kbservice.TenantOfFile(s.root, p); ok {
		return root
	}
	return s.root
}
