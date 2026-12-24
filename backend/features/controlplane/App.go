package controlplane

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/apps"
	"github.com/SgtFlame/foundation/backend/features/apps/installs"
	"github.com/SgtFlame/foundation/backend/features/apps/manifests"
	"github.com/SgtFlame/foundation/backend/features/apps/services/appservice"
	"github.com/SgtFlame/foundation/backend/features/controlplane/ctl"
	"github.com/SgtFlame/foundation/backend/features/live"
	"github.com/SgtFlame/foundation/backend/features/live/bus"
	"github.com/SgtFlame/foundation/backend/features/records"
	"github.com/SgtFlame/foundation/backend/features/records/entities"
)

// AppID is the infrastructure library app (forge 20b-2, iteration question
// 12): the desired state's entity types, installed only in the root
// tenant. Forge's Infrastructure app requires it.
const AppID = "infrastructure"

// The desired state's entity types.
const (
	EntityHost        = "infraHost"
	EntityProfile     = "infraProfile"
	EntityInstance    = "infraInstance"
	EntityUnit        = "infraUnit"
	EntityPackagePin  = "infraPackagePin"
	EntityEnrollment  = "infraEnrollment"
	EntityNatsAcct    = "infraNatsAccount"
	EntityNatsCluster = "infraNatsCluster"
	EntityChannel     = "infraChannel"
	EntityRollout     = "infraRollout"
	EntityScript      = "infraScript"
	EntityAptSource   = "infraAptSource"
	EntityWorkerPool  = "infraWorkerPool"
	EntityForward     = "infraForward" // forge 23g-2: a host's port going to an instance
	EntityContact     = "monContact"   // forge 72d-2: who a host mails
)

//go:embed infra
var infraFiles embed.FS

// Document is the infrastructure app as an export document, which SeedApp
// imports into the root tenant.
func Document() (apps.Document, error) {
	d := apps.Document{Format: apps.DocumentFormat, App: AppID, Version: 1, ExportedAt: time.Now().UTC()}
	raw, err := infraFiles.ReadFile("infra/app.json")
	if err != nil {
		return d, log.Wrap(err)
	}
	if err := json.Unmarshal(raw, &d.Manifest); err != nil {
		return d, log.Wrapf(err, "infra/app.json")
	}
	names, err := fs.Glob(infraFiles, "infra/entities/*.json")
	if err != nil {
		return d, log.Wrap(err)
	}
	sort.Strings(names)
	for _, n := range names {
		raw, err := infraFiles.ReadFile(n)
		if err != nil {
			return d, log.Wrap(err)
		}
		var e records.EntityType
		if err := json.Unmarshal(raw, &e); err != nil {
			return d, log.Wrapf(err, "%s", n)
		}
		e.Version = 1
		d.Parts.Entities = append(d.Parts.Entities, apps.EntityPart{ID: e.ID, Version: 1, Entity: e})
	}
	return d, nil
}

// RootArgs are the root tenant's service principal's arguments, which
// seeding and the followers act as.
func RootArgs(args features.ServiceArgs) features.ServiceArgs {
	return features.ServiceArgs{Ctx: args.Ctx, Principal: features.ServicePrincipal(features.RootTenantID), Meta: args.Meta}
}

// SeedApp imports the infrastructure app into the root tenant and installs
// it, once: an imported one is only installed, and an installed one is
// upgraded when this release changed its entity types (forge 23e-4a).
func SeedApp(args features.ServiceArgs, store live.Store, svc appservice.Service, b *bus.Bus) error {
	args = RootArgs(args)
	ctx := args.Context()
	if p, ok := store.(interface {
		Settle(context.Context, uint64, string) error
	}); ok {
		_ = p.Settle(ctx, features.RootTenantID, installs.Projector)
	}
	if in, ok := installs.Get(ctx, store, features.RootTenantID, AppID); ok {
		return upgradeApp(args, store, b, in)
	}
	if _, ok := manifests.GetVersion(args, store, AppID, 1); !ok {
		d, err := Document()
		if err != nil {
			return err
		}
		resp := svc.Import(appservice.ImportArgs{ServiceArgs: args, Document: d})
		if resp.Common.Code >= 300 && resp.Common.ErrorCode != "app_import_exists" {
			return log.Code("seed_failed").Errorf("cannot import the infrastructure app: %s", problems(resp.Common.Message, resp))
		}
	}
	raw, _ := json.Marshal(map[string]any{"version": 1})
	res := b.Execute(bus.Request{ServiceArgs: args, ID: "controlplane-install-" + AppID, Type: "app.install", Target: AppID, Args: raw})
	if res.Common.Code >= 300 {
		return log.Code("seed_failed").Errorf("cannot install the infrastructure app: %s", res.Common.Message)
	}
	log.Info(ctx, "installed the infrastructure app in the root tenant")
	return nil
}

// waiter is the store's WaitFor (project.Projections').
type waiter interface {
	WaitFor(ctx context.Context, tenant uint64, projector, key string, seq uint64, timeout time.Duration) (live.Projected, error)
}

// upgradeApp brings the installed app to this release's entity types
// (forge 23e-4a): each type whose published definition differs from
// Document's is imported and published, then the app is published and
// upgraded, so the records take the new fields. Every command is keyed by
// what it changes, so processes starting together change it once. It only
// adds a release's new entity types to the manifest and gives its roles
// the release's actions (since forge 23e-5a).
func upgradeApp(args features.ServiceArgs, store live.Store, b *bus.Bus, in apps.Install) error {
	ctx := args.Context()
	w, ok := store.(waiter)
	if !ok {
		return nil
	}
	doc, err := Document()
	if err != nil {
		return err
	}
	do := func(id, typ, target string, a any) (uint64, error) {
		raw, _ := json.Marshal(a)
		res := b.Execute(bus.Request{ServiceArgs: args, ID: id, Type: typ, Target: target, Args: raw, Actor: "controlplane"})
		if res.Common.Code >= 300 {
			return 0, log.Code("seed_failed").Errorf("cannot upgrade the infrastructure app: %s %s: %s", typ, target, problems(res.Common.Message, res.Problems))
		}
		return res.Seq, nil
	}
	changed := false
	for _, p := range byRelation(doc.Parts.Entities) {
		want := p.Entity
		want.Version = 0
		var have records.EntityType
		v, ok, err := store.Get(ctx, features.RootTenantID, entities.PublishedProjector, entities.TargetType+"."+p.ID)
		if err != nil {
			return log.Wrap(err)
		}
		if ok && json.Unmarshal(v.Value, &have) == nil {
			have.Version = 0
			if sameJSON(have.Fields, want.Fields) && have.Name == want.Name && have.Description == want.Description && have.TitleField == want.TitleField {
				if in.Version.Entities[p.ID] < pubOf(ctx, store, p.ID) {
					changed = true // published since the installed version
				}
				continue
			}
		}
		raw, _ := json.Marshal(want)
		seq, err := do("controlplane-entity-"+p.ID+"-"+ctl.ScriptKey(ctl.HashOf(raw))[7:23], "entity.import", p.ID, map[string]any{"entity": want})
		if err != nil {
			return err
		}
		dv, err := w.WaitFor(ctx, features.RootTenantID, entities.DraftProjector, entities.TargetType+"."+p.ID, seq, 10*time.Second)
		if err != nil {
			return log.Wrap(err)
		}
		var draft entities.Draft
		_ = json.Unmarshal(dv.Value, &draft)
		if draft.Published == 0 || draft.PublishedRev != draft.Rev {
			seq, err := do(fmt.Sprintf("controlplane-entity-publish-%s-%d", p.ID, draft.Rev), "entity.publish", p.ID, map[string]any{"rev": draft.Rev})
			if err != nil {
				return err
			}
			if _, err := w.WaitFor(ctx, features.RootTenantID, entities.PublishedProjector, entities.TargetType+"."+p.ID, seq, 10*time.Second); err != nil {
				return log.Wrap(err)
			}
		}
		changed = true
	}
	draft, ok := manifests.GetDraft(ctx, store, features.RootTenantID, AppID)
	if !ok {
		return log.Code("seed_failed").Errorf("the infrastructure app has no draft to publish")
	}
	// New entity types join the manifest, and changed roles take this
	// release's actions (forge 23e-5a: runs)
	var last uint64
	for _, id := range doc.Manifest.Entities {
		if slices.Contains(draft.Manifest.Entities, id) {
			continue
		}
		if last, err = do("controlplane-app-entity-"+id, "app.addEntity", AppID, map[string]any{"entity": id}); err != nil {
			return err
		}
	}
	for _, r := range doc.Manifest.Roles {
		i := slices.IndexFunc(draft.Manifest.Roles, func(h apps.Role) bool { return h.ID == r.ID })
		if i >= 0 && sameJSON(draft.Manifest.Roles[i], r) {
			continue
		}
		var a map[string]any
		raw, _ := json.Marshal(r)
		_ = json.Unmarshal(raw, &a)
		typ := "app.addRole"
		if i >= 0 {
			typ = "app.updateRole"
		}
		if last, err = do("controlplane-app-role-"+r.ID+"-"+ctl.ScriptKey(ctl.HashOf(raw))[7:23], typ, AppID, a); err != nil {
			return err
		}
	}
	if last > 0 {
		dv, err := w.WaitFor(ctx, features.RootTenantID, manifests.DraftProjector, manifests.TargetType+"."+AppID, last, 10*time.Second)
		if err != nil {
			return log.Wrap(err)
		}
		_ = json.Unmarshal(dv.Value, &draft)
		changed = true
	}
	if !changed && draft.PublishedRev == draft.Rev && in.Version.Version >= draft.Published {
		return nil
	}
	seq, err := do(fmt.Sprintf("controlplane-app-publish-%d-%s", draft.Rev, entitiesKey(ctx, store, doc)), "app.publish", AppID, map[string]any{"rev": draft.Rev})
	if err != nil {
		return err
	}
	dv, err := w.WaitFor(ctx, features.RootTenantID, manifests.DraftProjector, manifests.TargetType+"."+AppID, seq-1, 10*time.Second)
	if err != nil {
		return log.Wrap(err)
	}
	_ = json.Unmarshal(dv.Value, &draft)
	if in.Version.Version >= draft.Published {
		return nil
	}
	if _, err := w.WaitFor(ctx, features.RootTenantID, manifests.VersionProjector, manifests.VersionTargetType+"."+apps.VersionID(AppID, draft.Published), seq, 10*time.Second); err != nil {
		return log.Wrap(err)
	}
	seq, err = do(fmt.Sprintf("controlplane-upgrade-%s-%d", AppID, draft.Published), "app.upgrade", AppID, map[string]any{})
	if err != nil {
		return err
	}
	if _, err := w.WaitFor(ctx, features.RootTenantID, installs.Projector, installs.TargetType+"."+AppID, seq, 10*time.Second); err != nil {
		return log.Wrap(err)
	}
	log.Info(ctx, "upgraded the infrastructure app in the root tenant to version %d", draft.Published)
	return nil
}

// byRelation puts each entity type after those its relations name, since
// importing one that names a type not there yet is refused: a release that
// adds monAlert and monRule must import monRule first, whatever the files'
// order. Otherwise the order is kept.
func byRelation(parts []apps.EntityPart) []apps.EntityPart {
	out := make([]apps.EntityPart, 0, len(parts))
	seen := map[string]bool{}
	var take func(p apps.EntityPart)
	take = func(p apps.EntityPart) {
		if seen[p.ID] {
			return
		}
		seen[p.ID] = true
		for _, f := range p.Entity.Fields {
			if f.Relation == nil {
				continue
			}
			if i := slices.IndexFunc(parts, func(o apps.EntityPart) bool { return o.ID == f.Relation.Entity }); i >= 0 {
				take(parts[i])
			}
		}
		out = append(out, p)
	}
	for _, p := range parts {
		take(p)
	}
	return out
}

// pubOf is an entity type's last published version, 0 when none.
func pubOf(ctx context.Context, store live.Store, id string) int {
	var d entities.Draft
	v, ok, err := store.Get(ctx, features.RootTenantID, entities.DraftProjector, entities.TargetType+"."+id)
	if err != nil || !ok || json.Unmarshal(v.Value, &d) != nil {
		return 0
	}
	return d.Published
}

// entitiesKey tells one set of the app's published entity types from
// another in a command id.
func entitiesKey(ctx context.Context, store live.Store, doc apps.Document) string {
	var b strings.Builder
	for _, p := range doc.Parts.Entities {
		fmt.Fprintf(&b, "%s=%d;", p.ID, pubOf(ctx, store, p.ID))
	}
	return ctl.ScriptKey(ctl.HashOf([]byte(b.String())))[7:23]
}

// sameJSON compares two values as JSON.
func sameJSON(a, b any) bool {
	ra, _ := json.Marshal(a)
	rb, _ := json.Marshal(b)
	return string(ra) == string(rb)
}

func problems(msg string, v any) string {
	raw, _ := json.Marshal(v)
	s := string(raw)
	if len(s) > 600 {
		s = s[:600]
	}
	return strings.TrimSpace(fmt.Sprintf("%s %s", msg, s))
}

// ScriptKeyPath is where the root tenant's script signing key is kept
// (forge 20c-3): with the deployment's NATS keys, else in the data
// directory.
func ScriptKeyPath(keysDir, dataDir string) string {
	if keysDir != "" {
		return filepath.Join(keysDir, "script-signing.key")
	}
	return filepath.Join(dataDir, "script-signing.key")
}

// RepoKey is RepoKeyFile over the deployment's keys wherever they are
// (forge 23e-3a: a directory or Vault); "" without keys or a key.
func RepoKey(keys ctl.KeyStore) func() string {
	return func() string {
		if keys == nil {
			return ""
		}
		raw, err := keys.Get("repo-signing.asc")
		if err != nil {
			return ""
		}
		return string(raw)
	}
}

// RepoKeyFile reads the first-party repository's armored public key
// (forge 20f-1), repo-signing.asc with the deployment's keys, each time it
// is asked, so a new key reaches desired state at the next change; "" when
// there is none.
func RepoKeyFile(keysDir string) func() string {
	return func() string {
		if keysDir == "" {
			return ""
		}
		raw, err := os.ReadFile(filepath.Join(keysDir, "repo-signing.asc"))
		if err != nil {
			return ""
		}
		return string(raw)
	}
}
