package controlplane_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/apps"
	"github.com/SgtFlame/foundation/backend/features/apps/installs"
	"github.com/SgtFlame/foundation/backend/features/apps/manifests"
	"github.com/SgtFlame/foundation/backend/features/apps/services/appservice"
	"github.com/SgtFlame/foundation/backend/features/controlplane"
	"github.com/SgtFlame/foundation/backend/features/controlplane/ctl"
	"github.com/SgtFlame/foundation/backend/features/live/bus"
	"github.com/SgtFlame/foundation/backend/features/records"
	"github.com/SgtFlame/foundation/backend/features/records/entities"
)

const libText = "# shellcheck shell=bash\nsay() { echo \"said: $*\"; }\n"

const stepText = "#!/usr/bin/env bash\n# hello.sh: says hello\nset -euo pipefail\ndeclare -F say >/dev/null || source \"$(dirname \"$0\")/lib.sh\"\nsay hello\n"

// writeBuiltins writes a folder of built-in scripts: a library and a step
// including it.
func writeBuiltins(t *testing.T, step string) string {
	t.Helper()
	dir := t.TempDir()
	index := `{"scripts": [
	  {"name": "lib", "title": "Shared functions", "file": "lib.sh", "library": true},
	  {"name": "steps/hello", "title": "Say hello", "description": "Says hello", "file": "steps/hello.sh", "includes": ["lib"]}
	]}`
	files := map[string]string{controlplane.BuiltinsIndex: index, "lib.sh": libText, "steps/hello.sh": step}
	for name, text := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestCheckScriptComments(t *testing.T) {
	for content, ok := range map[string]bool{
		"#!/usr/bin/env bash\nset -euo pipefail\n":                   true,
		"#!/usr/bin/env bash\n# what it does\n\nset -euo pipefail\n": true,
		"#!/usr/bin/env bash\necho early\nset -euo pipefail\n":       false,
		"set -euo pipefail\n":                                        false,
		"#!/bin/sh\nset -euo pipefail\n":                             false,
	} {
		if err := ctl.CheckScript(content); (err == nil) != ok {
			t.Errorf("CheckScript(%q) = %v, want ok %v", content, err, ok)
		}
	}
}

func TestJoin(t *testing.T) {
	got, err := controlplane.Join(stepText, []string{"builtin_lib"}, map[string]string{"builtin_lib": libText})
	if err != nil {
		t.Fatal(err)
	}
	want := "#!/usr/bin/env bash\n# hello.sh: says hello\nset -euo pipefail\n# ---- included: builtin_lib ----\n" + libText +
		"# ---- end of builtin_lib ----\ndeclare -F say >/dev/null || source \"$(dirname \"$0\")/lib.sh\"\nsay hello\n"
	if got != want {
		t.Fatalf("joined:\n%s\nwant:\n%s", got, want)
	}
	if same, _ := controlplane.Join(stepText, nil, nil); same != stepText {
		t.Fatal("a script without includes is not its own text")
	}
	if _, err := controlplane.Join(stepText, []string{"builtin_other"}, map[string]string{}); err == nil {
		t.Fatal("including a script that is not a library was allowed")
	}
}

func TestLoadBuiltins(t *testing.T) {
	b, err := controlplane.LoadBuiltins(writeBuiltins(t, stepText))
	if err != nil {
		t.Fatal(err)
	}
	if len(b) != 2 || b[1].Content != stepText || !b[0].Library || controlplane.BuiltinRecord(b[1].Name) != "builtin_steps_hello" {
		t.Fatalf("built-ins: %+v", b)
	}
	if _, err := controlplane.LoadBuiltins(writeBuiltins(t, "echo no shebang\n")); err == nil {
		t.Fatal("a step that fails CheckScript was loaded")
	}
	dir := writeBuiltins(t, stepText)
	_ = os.WriteFile(filepath.Join(dir, controlplane.BuiltinsIndex), []byte(`{"scripts": [{"name": "x", "file": "../outside.sh"}]}`), 0o644)
	if _, err := controlplane.LoadBuiltins(dir); err == nil {
		t.Fatal("a file outside the folder was loaded")
	}
}

// TestBuiltinScripts: built-ins become records, the library is not signed
// alone and a step is signed joined with it; a new release updates an
// unedited script and marks an edited one.
func TestBuiltinScripts(t *testing.T) {
	ctx := context.Background()
	s := newStack(t)
	builtins, err := controlplane.LoadBuiltins(writeBuiltins(t, stepText))
	if err != nil {
		t.Fatal(err)
	}
	if err := controlplane.SeedBuiltins(ctx, s.deps, builtins); err != nil {
		t.Fatal(err)
	}
	if err := controlplane.SeedBuiltins(ctx, s.deps, builtins); err != nil {
		t.Fatalf("seeding again: %v", err)
	}
	joined, _ := controlplane.Join(stepText, []string{"builtin_lib"}, map[string]string{"builtin_lib": libText})
	var hash string
	until(t, "the step is signed joined with its library", func() bool {
		_ = json.Unmarshal([]byte(s.field(controlplane.EntityScript, "builtin_steps_hello", "hash")), &hash)
		return hash == ctl.HashOf([]byte(joined))
	})
	kept, err := s.ctl.FetchScript(ctx, hash, []string{ctl.PublicKey(s.key)})
	if err != nil || string(kept) != joined {
		t.Fatalf("the kept script: %v\n%s", err, kept)
	}
	if h := s.field(controlplane.EntityScript, "builtin_lib", "hash"); h != "" && h != `""` && h != "null" {
		t.Fatalf("the library was signed: %s", h)
	}
	if got := s.field(controlplane.EntityScript, "builtin_steps_hello", "builtin"); got != `"steps/hello"` {
		t.Fatalf("builtin: %s", got)
	}

	// A new release: the library changes (no one edited it), the step too,
	// but a person had edited the step
	edited := strings.Replace(stepText, "say hello", "say hello there", 1)
	s.set(controlplane.EntityScript, "builtin_steps_hello", map[string]any{"content": edited})
	newStep := strings.Replace(stepText, "say hello", "say good day", 1)
	dir := writeBuiltins(t, newStep)
	newLib := libText + "shout() { say \"$*!\"; }\n"
	_ = os.WriteFile(filepath.Join(dir, "lib.sh"), []byte(newLib), 0o644)
	next, err := controlplane.LoadBuiltins(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := controlplane.SeedBuiltins(ctx, s.deps, next); err != nil {
		t.Fatal(err)
	}
	var content, builtinContent string
	until(t, "the unedited library takes the new text", func() bool {
		_ = json.Unmarshal([]byte(s.field(controlplane.EntityScript, "builtin_lib", "content")), &content)
		return content == newLib
	})
	until(t, "the edited step keeps its content and gets the new built-in", func() bool {
		_ = json.Unmarshal([]byte(s.field(controlplane.EntityScript, "builtin_steps_hello", "builtinContent")), &builtinContent)
		return builtinContent == newStep
	})
	_ = json.Unmarshal([]byte(s.field(controlplane.EntityScript, "builtin_steps_hello", "content")), &content)
	if content != edited || s.field(controlplane.EntityScript, "builtin_steps_hello", "builtinChanged") != "true" {
		t.Fatalf("the edited step: content %q, changed %s", content, s.field(controlplane.EntityScript, "builtin_steps_hello", "builtinChanged"))
	}
	rejoined, _ := controlplane.Join(edited, []string{"builtin_lib"}, map[string]string{"builtin_lib": newLib})
	until(t, "the edited step is signed again with the new library", func() bool {
		_ = json.Unmarshal([]byte(s.field(controlplane.EntityScript, "builtin_steps_hello", "hash")), &hash)
		return hash == ctl.HashOf([]byte(rejoined))
	})

	// Reset to built-in, then back to the edit (forge 23e-4b): a text seen
	// before is signed again, its hash reported again
	for i, text := range []string{newStep, edited} {
		s.set(controlplane.EntityScript, "builtin_steps_hello", map[string]any{"content": text})
		want, _ := controlplane.Join(text, []string{"builtin_lib"}, map[string]string{"builtin_lib": newLib})
		until(t, fmt.Sprintf("step %d's text is signed again", i), func() bool {
			_ = json.Unmarshal([]byte(s.field(controlplane.EntityScript, "builtin_steps_hello", "hash")), &hash)
			return hash == ctl.HashOf([]byte(want))
		})
	}
}

// TestSeedAppUpgrades: seeding an installed app again changes nothing, and
// an app installed by an older release (its infraScript type without the
// built-in fields) is upgraded to this release's types.
func TestSeedAppUpgrades(t *testing.T) {
	ctx := context.Background()
	s := newStack(t)
	args := controlplane.RootArgs(features.ServiceArgs{Ctx: ctx})
	in, _ := installs.Get(ctx, s.p, features.RootTenantID, controlplane.AppID)
	if in.Version.Version != 1 {
		t.Fatalf("seeding twice installed version %d", in.Version.Version)
	}

	// An older release's infraScript: no built-in fields
	doc, err := controlplane.Document()
	if err != nil {
		t.Fatal(err)
	}
	var old records.EntityType
	for _, p := range doc.Parts.Entities {
		if p.ID == controlplane.EntityScript {
			old = p.Entity
		}
	}
	old.Version = 0
	old.Fields = old.Fields[:5]
	send := func(id, typ, target string, a any) uint64 {
		raw, _ := json.Marshal(a)
		res := s.bus.Execute(bus.Request{ServiceArgs: args, ID: id, Type: typ, Target: target, Args: raw})
		if res.Common.Code >= 300 {
			t.Fatalf("%s: %s %+v", typ, res.Common.Message, res.Problems)
		}
		return res.Seq
	}
	seq := send("old-import", "entity.import", controlplane.EntityScript, map[string]any{"entity": old})
	v, err := s.p.WaitFor(ctx, features.RootTenantID, entities.DraftProjector, entities.TargetType+"."+controlplane.EntityScript, seq, 5e9)
	if err != nil {
		t.Fatal(err)
	}
	var d entities.Draft
	_ = json.Unmarshal(v.Value, &d)
	seq = send("old-publish", "entity.publish", controlplane.EntityScript, map[string]any{"rev": d.Rev})
	if _, err := s.p.WaitFor(ctx, features.RootTenantID, entities.PublishedProjector, entities.TargetType+"."+controlplane.EntityScript, seq, 5e9); err != nil {
		t.Fatal(err)
	}

	// ... whose manifest lacked infraRunMachine (forge 23e-5a) and whose
	// roles did not name it
	var lastSeq uint64
	for _, r := range doc.Manifest.Roles {
		var kept []string
		for _, a := range r.Actions {
			if !strings.HasPrefix(a, "entity:infraRunMachine.") {
				kept = append(kept, a)
			}
		}
		lastSeq = send("old-role-"+r.ID, "app.updateRole", controlplane.AppID, map[string]any{"id": r.ID, "actions": kept})
	}
	lastSeq = send("old-entities", "app.removeEntity", controlplane.AppID, map[string]any{"entity": "infraRunMachine"})
	if _, err := s.p.WaitFor(ctx, features.RootTenantID, manifests.DraftProjector, manifests.TargetType+"."+controlplane.AppID, lastSeq, 5e9); err != nil {
		t.Fatal(err)
	}

	if err := controlplane.SeedApp(args, s.p, s.svc, s.bus); err != nil {
		t.Fatal(err)
	}
	in, _ = installs.Get(ctx, s.p, features.RootTenantID, controlplane.AppID)
	if !slices.Contains(in.Version.Manifest.Entities, "infraRunMachine") || !slices.Contains(in.Version.Manifest.Roles[0].Actions, "entity:infraRunMachine.read") {
		t.Fatalf("the upgraded app lacks infraRunMachine: %v %v", in.Version.Manifest.Entities, in.Version.Manifest.Roles[0].Actions)
	}
	if in.Version.Version < 2 {
		t.Fatalf("the app was not upgraded: version %d", in.Version.Version)
	}
	v, _, _ = s.p.Get(ctx, features.RootTenantID, entities.PublishedProjector, entities.TargetType+"."+controlplane.EntityScript)
	if !strings.Contains(string(v.Value), `"builtinChanged"`) {
		t.Fatal("the published infraScript lacks this release's fields")
	}
	upgraded := in.Version.Version
	if err := controlplane.SeedApp(args, s.p, s.svc, s.bus); err != nil {
		t.Fatal(err)
	}
	in, _ = installs.Get(ctx, s.p, features.RootTenantID, controlplane.AppID)
	if in.Version.Version != upgraded {
		t.Fatalf("seeding again upgraded once more: %d after %d", in.Version.Version, upgraded)
	}
	// The new fields take values
	id := s.create(controlplane.EntityScript, map[string]any{"title": "Lib", "content": libText, "library": true})
	until(t, "the library field is kept", func() bool { return s.field(controlplane.EntityScript, id, "library") == "true" })
}

// TestSeedAppUpgradesFromAnyType: an app installed by a release that had
// none of the types that name another is upgraded, whatever order the new
// types' files are in: v0.3.3 had neither monAlert nor the monRule it names,
// and v0.3.4 could not start over it.
func TestSeedAppUpgradesFromAnyType(t *testing.T) {
	doc, err := controlplane.Document()
	if err != nil {
		t.Fatal(err)
	}
	// The older release: only the types that stand alone and are named by none
	named := map[string]bool{}
	for _, p := range doc.Parts.Entities {
		for _, f := range p.Entity.Fields {
			if f.Relation != nil && f.Relation.Entity != "user" {
				named[p.ID], named[f.Relation.Entity] = true, true
			}
		}
	}
	if !named["monAlert"] || !named["monRule"] {
		t.Fatalf("monAlert no longer names monRule: %v", named)
	}
	old := doc
	old.Parts.Entities = slices.DeleteFunc(slices.Clone(doc.Parts.Entities), func(p apps.EntityPart) bool { return named[p.ID] })
	old.Manifest.Entities = slices.DeleteFunc(slices.Clone(doc.Manifest.Entities), func(id string) bool { return named[id] })
	old.Manifest.Roles = slices.Clone(doc.Manifest.Roles)
	for i := range old.Manifest.Roles {
		r := &old.Manifest.Roles[i]
		r.Actions = slices.DeleteFunc(slices.Clone(r.Actions), func(a string) bool {
			id, _, _ := strings.Cut(strings.TrimPrefix(a, "entity:"), ".")
			return named[id]
		})
	}

	s := newStackAfter(t, func(args features.ServiceArgs, svc appservice.Service, b *bus.Bus) {
		args = controlplane.RootArgs(args)
		if resp := svc.Import(appservice.ImportArgs{ServiceArgs: args, Document: old}); resp.Common.Code >= 300 {
			t.Fatalf("the older release's app: %s %+v", resp.Common.Message, resp)
		}
		if res := b.Execute(bus.Request{ServiceArgs: args, ID: "old-install", Type: "app.install", Target: controlplane.AppID, Args: json.RawMessage(`{"version":1}`)}); res.Common.Code >= 300 {
			t.Fatalf("the older release's install: %s", res.Common.Message)
		}
	})
	in, _ := installs.Get(context.Background(), s.p, features.RootTenantID, controlplane.AppID)
	if in.Version.Version != 2 {
		t.Fatalf("the app was upgraded to version %d, not 2", in.Version.Version)
	}
	for _, id := range doc.Manifest.Entities {
		if !slices.Contains(in.Version.Manifest.Entities, id) {
			t.Errorf("the upgraded app lacks %s", id)
		}
	}
}
