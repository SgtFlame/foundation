package wiring

import (
	"github.com/SgtFlame/foundation/backend/features/extensions"
	textnodes "github.com/SgtFlame/foundation/backend/features/text/nodes"
	"github.com/SgtFlame/foundation/backend/features/text/pdfdoc"
)

// PDF documents (forge 55e): Render PDF, which draws a document layout as a
// PDF in a child of this program, for billing's invoices and quotes.
func init() {
	Register(Feature{
		Name: "pdf",
		Contribute: func(reg *extensions.Registry, env *Env) error {
			textnodes.ContributePDF(reg, func() pdfdoc.Renderer {
				if exe := env.Executable(); exe != "" {
					return pdfdoc.Child(exe)
				}
				return nil
			})
			return nil
		},
	})
}
