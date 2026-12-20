package wiring

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	feat "github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/apps/installs"
	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/guides"
	"github.com/SgtFlame/foundation/backend/features/live/bus"
	"github.com/SgtFlame/foundation/backend/features/records"
	recordsdata "github.com/SgtFlame/foundation/backend/features/records/data"
	"github.com/SgtFlame/foundation/backend/features/speech"
)

// lessonGuide is the guide a published guided lesson names (a post of a
// lessons channel, forge 170k-7), when the principal may read it: the
// record's own access and read rule decide, as records.get does.
func lessonGuide(args feat.ServiceArgs, env *Env, lesson string) (string, bool) {
	const entity = "nexusMessage"
	res := records.Resource(args.Principal, entity)
	if authz.Check(args.Context(), args.Principal, "record.read", res).Err("record.read", res) != nil {
		return "", false
	}
	r, _, err := recordsdata.Get(args, env.RecordDeps(), entity, lesson)
	if err != nil || r == nil {
		return "", false
	}
	str := func(f string) string {
		var v string
		_ = json.Unmarshal(r[f], &v)
		return v
	}
	var draft, deleted bool
	_ = json.Unmarshal(r["draft"], &draft)
	_ = json.Unmarshal(r["deleted"], &deleted)
	if str("lessonKind") != "guided" || draft || deleted {
		return "", false
	}
	return str("lessonGuide"), str("lessonGuide") != ""
}

// Guides (forge 170k-2): guides as definitions on the def stream, their
// ops, guide.list, guide.describe and guide.check; an until may name an
// installed app's command (<appId>.<name>). Narration (forge 170k-5):
// clips spoken on the tenant's text to speech connection by the
// guides-narrate job, kept in the record files store.
func init() {
	Register(Feature{
		Name: "guides",
		Contribute: func(reg *extensions.Registry, env *Env) error {
			guides.ContributeAccess(reg)
			guides.Contribute(reg, func() guides.Deps {
				if env == nil || env.Records == nil {
					return guides.Deps{}
				}
				store := env.RecordDeps().Projections
				return guides.Deps{
					Store:  store,
					Files:  clipFiles(env),
					Outbox: env.Outbox,
					Speak: func(args feat.ServiceArgs, a speech.SynthesizeArgs) (speech.Synthesized, *connectors.Error) {
						return speech.Synthesize(args, speechDeps(env), "", a)
					},
					Voices: func(args feat.ServiceArgs, language string) (speech.Voices, *connectors.Error) {
						return speech.ListVoices(args, speechDeps(env), "", language)
					},
					LessonGuide: func(args feat.ServiceArgs, lesson string) (string, bool) {
						return lessonGuide(args, env, lesson)
					},
					Send: func(args feat.ServiceArgs, command, target string, a any) error {
						b := env.RecordDeps().Bus
						if b == nil {
							return fmt.Errorf("there is no command bus here")
						}
						raw, _ := json.Marshal(a)
						res := b.Execute(bus.Request{ServiceArgs: args, ID: command + "-" + strconv.FormatUint(feat.NewTSID(), 36), Type: command, Target: target, Args: raw})
						if res.Common.Code >= 300 {
							msg := res.Common.Message
							if len(res.Problems) > 0 {
								msg += ": " + res.Problems[0].Message
							}
							return fmt.Errorf("%s: %s", command, msg)
						}
						return nil
					},
					Command: func(args feat.ServiceArgs, name string) bool {
						app, cmd, ok := strings.Cut(name, ".")
						if !ok {
							return false
						}
						in, ok := installs.Running(args.Context(), store, args.Principal.TenantID, app)
						if !ok && args.Principal.TenantID == feat.GlobalTenantID {
							// Axiom's own guides are played in every member
							// tenant, so an app's command they wait for is
							// checked against the default tenant's installs,
							// where the deployment's apps are (forge 170k-8)
							in, ok = installs.Running(args.Context(), store, feat.LocalTenantID, app)
						}
						if !ok {
							return false
						}
						for _, c := range in.Version.Manifest.Commands {
							if c.Type == cmd {
								return true
							}
						}
						return false
					},
				}
			})
			return nil
		},
	})
}

// clipFiles is the record files store as guides keep clips in it, nil
// before it is made.
func clipFiles(env *Env) guides.ClipFiles {
	if f := env.RecordFiles(); f != nil {
		return f
	}
	return nil
}
