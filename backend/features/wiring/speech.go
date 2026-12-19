package wiring

import (
	"context"
	"time"

	feat "github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/connectors/connections"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	recordsfiles "github.com/SgtFlame/foundation/backend/features/records/files"
	"github.com/SgtFlame/foundation/backend/features/speech"
	"github.com/SgtFlame/foundation/backend/features/speech/azure"
	"github.com/SgtFlame/foundation/backend/features/speech/speechtest"
)

// speechEnv is the env the speech feature was contributed with, read by
// its in-process types when a call comes.
var speechEnv *Env

// Speech (forge 170k-4): speech.synthesize@1, the Azure AI Speech type,
// the Speech test server with its control call and the Synthesize speech
// node, speaking on the tenant's first text to speech connection the
// caller may use and charged to usage by the character.
func init() {
	Register(Feature{
		Name: "speech",
		Contribute: func(reg *extensions.Registry, env *Env) error {
			speechEnv = env
			speech.Contribute(reg)
			speechtest.Contribute(reg)
			speech.ContributeNodes(reg, func() speech.Deps { return speechDeps(env) })
			speechtest.ContributeLive(reg, func() connections.Deps { return env.Connections() }) // speechtest.call, for forge speechtest
			return nil
		},
		Adapter: func(o *adapter.Options) {
			files := func() recordsfiles.Files {
				if speechEnv == nil {
					return nil
				}
				return speechEnv.RecordFiles()
			}
			o.Types = append(o.Types, speechtest.Type(), azure.Type())
			o.Contracts = append(o.Contracts, speech.Contract(), speechtest.ControlContract())
			o.Impls = append(o.Impls, speechtest.Default.Impl(files), azure.Impl(azure.Options{Files: files}))
		},
	})
}

// defaultSpeech is the tenant's first speech.synthesize connection the
// caller may use, "" when none (text to speech is then off).
func defaultSpeech(args feat.ServiceArgs, d connections.Deps) string {
	if d.Projections == nil {
		return ""
	}
	list, err := connections.List(args, d, "", speech.ContractRef)
	if err != nil {
		return ""
	}
	for _, v := range list {
		if connections.Usable(v.Connection) == "" && d.CheckUse(args, v.Connection) == nil {
			return v.ID
		}
	}
	return ""
}

// speechDeps is how speaking is wired: the connector bus, usage by the
// character and the tenant's first text to speech connection.
func speechDeps(env *Env) speech.Deps {
	return speech.Deps{
		Connectors: env.Connectors(),
		Meter: func(ctx context.Context, provider, op string, status int, start time.Time, cost int64, currency string) {
			env.Recorder().Charge(ctx, speech.Feature, provider, op, status, start, cost, currency)
		},
		Default: func(args feat.ServiceArgs) string { return defaultSpeech(args, env.Connections()) },
	}
}
