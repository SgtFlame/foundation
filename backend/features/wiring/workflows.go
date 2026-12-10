package wiring

import (
	"github.com/SgtFlame/foundation/backend/features/extensions"
	workflowhooks "github.com/SgtFlame/foundation/backend/features/workflows/hooks"
	workflowsnodes "github.com/SgtFlame/foundation/backend/features/workflows/nodes"
	"github.com/gin-gonic/gin"
)

// Workflows (forge 50a): the nodes the workflows library app's engine
// graphs use, and a workflow's webhook at /hooks/wf/<token> (50a-3). The
// app itself is seeded by Forge's starter.
func init() {
	Register(Feature{
		Name: "workflows",
		Contribute: func(reg *extensions.Registry, env *Env) error {
			workflowsnodes.Contribute(reg)
			return nil
		},
		Routes: func(router gin.IRouter, env *Env) {
			workflowhooks.Register(router, func() workflowhooks.Deps {
				return workflowhooks.Deps{Records: env.RecordDeps(), JetStream: env.JetStreamFor}
			})
		},
	})
}
