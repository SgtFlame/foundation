package wiring

import (
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/connectors/connections"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/messaging"
	"github.com/SgtFlame/foundation/backend/features/messaging/discord"
	"github.com/SgtFlame/foundation/backend/features/messaging/msgtest"
	"github.com/SgtFlame/foundation/backend/features/messaging/slack"
	"github.com/SgtFlame/foundation/backend/features/messaging/teams"
)

// Messaging (forge 26f-1): chat.messaging@1, the contract for outside chat
// services, the Messaging test server with its control call, and Slack
// (26g), signed in with Slack and pushing events to the connection's hook,
// Discord (26h), a bot whose Gateway the leased event source holds, and
// Microsoft Teams (26i), signed in with Microsoft, its Graph
// subscriptions registered on the connection's hook.
func init() {
	Register(Feature{
		Name: "messaging",
		Contribute: func(reg *extensions.Registry, env *Env) error {
			messaging.Contribute(reg)
			connectors.ContributeBuiltins(reg, "messaging", nil, []connectors.Type{slack.Type(), discord.Type(), teams.Type()})
			msgtest.Contribute(reg)
			msgtest.ContributeLive(reg, func() connections.Deps { return env.Connections() }) // msgtest.call, for forge msgtest
			return nil
		},
		Adapter: func(o *adapter.Options) {
			o.Types = append(o.Types, msgtest.Type(), slack.Type(), discord.Type(), teams.Type())
			o.Contracts = append(o.Contracts, messaging.Contract(), msgtest.ControlContract())
			o.Impls = append(o.Impls, msgtest.Default.Impl(), slack.Impl(slack.Options{}), discord.Impl(discord.Options{}), teams.Impl(teams.Options{}))
		},
	})
}
