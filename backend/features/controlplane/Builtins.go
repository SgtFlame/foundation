package controlplane

import (
	"context"
	"encoding/json"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/controlplane/ctl"
	"github.com/SgtFlame/foundation/backend/features/live/bus"
	"github.com/SgtFlame/foundation/backend/features/records/data"
)

// Built-in scripts (forge 23e-4a): scripts a release ships, seeded at
// start as infraScript records of the root tenant, so what an operator
// runs from a terminal is what the Infrastructure app keeps, signs and
// later runs. A release's scripts are a folder with an index,
// BuiltinsIndex, naming each script's file; serve reads it from
// --infra-scripts.

// BuiltinsIndex is the index file of a folder of built-in scripts.
const BuiltinsIndex = "scripts.json"

// Builtin is one built-in script as a release ships it.
type Builtin struct {
	// Name is the script's name in its release, such as steps/nats; its
	// record's id is BuiltinRecord(Name).
	Name        string `json:"name"`
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	// File is its file, relative to the index.
	File string `json:"file"`
	// Library marks a script other scripts include, never run alone.
	Library bool `json:"library,omitempty"`
	// Includes are the names of the libraries joined into it when it is
	// signed, in order.
	Includes []string `json:"includes,omitempty"`
	// Content is the file's text, read by LoadBuiltins.
	Content string `json:"-"`
}

var builtinName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*(/[a-z0-9][a-z0-9-]*)*$`)

// BuiltinRecord is a built-in script's record id: builtin_ and its name,
// each / a _ (steps/nats is builtin_steps_nats).
func BuiltinRecord(name string) string {
	return "builtin_" + strings.ReplaceAll(name, "/", "_")
}

// LoadBuiltins reads a folder's index and the scripts it names. A script
// must name a file inside the folder, include only libraries the index
// names, and (when it is not a library) pass CheckScript once joined.
func LoadBuiltins(dir string) ([]Builtin, error) {
	raw, err := os.ReadFile(filepath.Join(dir, BuiltinsIndex))
	if err != nil {
		return nil, log.Code("bad_builtins").Wrapf(err, "reading the built-in scripts' index")
	}
	var idx struct {
		Scripts []Builtin `json:"scripts"`
	}
	if err := json.Unmarshal(raw, &idx); err != nil {
		return nil, log.Code("bad_builtins").Wrapf(err, "%s", BuiltinsIndex)
	}
	libs := map[string]string{}
	seen := map[string]bool{}
	for i := range idx.Scripts {
		b := &idx.Scripts[i]
		if !builtinName.MatchString(b.Name) || seen[b.Name] {
			return nil, log.Code("bad_builtins").Errorf("%s: %q is not a new script name (lower case words separated by /)", BuiltinsIndex, b.Name)
		}
		seen[b.Name] = true
		clean := path.Clean(b.File)
		if b.File == "" || path.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, "../") {
			return nil, log.Code("bad_builtins").Errorf("%s: %s's file %q is not inside the folder", BuiltinsIndex, b.Name, b.File)
		}
		content, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(clean)))
		if err != nil {
			return nil, log.Code("bad_builtins").Wrapf(err, "%s's file", b.Name)
		}
		b.Content = string(content)
		if b.Title == "" {
			b.Title = b.Name
		}
		if b.Library {
			if len(b.Includes) > 0 {
				return nil, log.Code("bad_builtins").Errorf("%s: the library %s includes others", BuiltinsIndex, b.Name)
			}
			libs[BuiltinRecord(b.Name)] = b.Content
		}
	}
	for _, b := range idx.Scripts {
		if b.Library {
			continue
		}
		ids := make([]string, len(b.Includes))
		for i, n := range b.Includes {
			ids[i] = BuiltinRecord(n)
		}
		joined, err := Join(b.Content, ids, libs)
		if err == nil {
			err = ctl.CheckScript(joined)
		}
		if err != nil {
			return nil, log.Code("bad_builtins").Wrapf(err, "%s", b.Name)
		}
	}
	return idx.Scripts, nil
}

// Join is the script a daemon runs: content with each library it includes
// (by record id, its text in libs) put in, in order, right after its set
// -euo pipefail line, between marker comments. What is signed is the
// joined script, so a run is exactly what was signed; content alone runs
// from a terminal, sourcing the libraries itself.
func Join(content string, includes []string, libs map[string]string) (string, error) {
	if len(includes) == 0 {
		return content, nil
	}
	lines := strings.SplitAfter(content, "\n")
	at := slices.IndexFunc(lines, func(l string) bool { return strings.TrimSpace(l) == "set -euo pipefail" })
	if at < 0 {
		return "", log.Code("bad_script").Errorf("a script that includes libraries has a set -euo pipefail line")
	}
	var b strings.Builder
	for _, l := range lines[:at+1] {
		b.WriteString(l)
	}
	if !strings.HasSuffix(lines[at], "\n") {
		b.WriteString("\n")
	}
	for _, id := range includes {
		lib, ok := libs[id]
		if !ok {
			return "", log.Code("bad_include").Errorf("the script includes %s, which is not a library", id)
		}
		b.WriteString("# ---- included: " + id + " ----\n")
		b.WriteString(lib)
		if !strings.HasSuffix(lib, "\n") {
			b.WriteString("\n")
		}
		b.WriteString("# ---- end of " + id + " ----\n")
	}
	for _, l := range lines[at+1:] {
		b.WriteString(l)
	}
	return b.String(), nil
}

// SeedBuiltins keeps the built-in scripts' records as the release ships
// them (forge 23e-4a). A missing one is made. One whose built-in changed
// takes the new text when nobody edited it (its content is still the old
// built-in); an edited one keeps its content, gets the new built-in in
// builtinContent and is marked builtinChanged, for a person to compare
// and reset. A record whose built-in a release no longer ships is left as
// it is. Each change is keyed by the built-in's hash, so every process
// seeding at once changes it once.
func SeedBuiltins(ctx context.Context, d Deps, builtins []Builtin) error {
	args := rootArgs(ctx)
	if err := d.Projections.Settle(ctx, features.RootTenantID, "records.record"); err != nil {
		return log.Wrap(err)
	}
	for _, b := range builtins {
		id := BuiltinRecord(b.Name)
		hash := ctl.HashOf([]byte(b.Content))
		includes := make([]string, len(b.Includes))
		for i, n := range b.Includes {
			includes[i] = BuiltinRecord(n)
		}
		meta := map[string]any{"title": b.Title, "description": b.Description, "builtin": b.Name, "library": b.Library, "includes": includes}
		r, _, err := data.Get(args, d.Data, EntityScript, id)
		if err != nil {
			return log.Wrap(err)
		}
		if r == nil {
			values := map[string]any{"content": b.Content, "builtinContent": b.Content, "builtinHash": hash, "builtinChanged": false}
			for k, v := range meta {
				values[k] = v
			}
			a, _ := json.Marshal(map[string]any{"entity": EntityScript, "values": values})
			res := d.Bus.Execute(bus.Request{ServiceArgs: args, ID: "ctl-builtin-" + id + "-" + ctl.ScriptKey(hash), Type: "record.create", Target: id, Args: a, Actor: "controlplane"})
			if res.Common.Code >= 300 {
				if again, _, _ := data.Get(args, d.Data, EntityScript, id); again == nil {
					return log.Code("seed_failed").Errorf("cannot make the built-in script %s: %s", b.Name, res.Common.Message)
				}
			}
			continue
		}
		key := "ctl-builtin-" + id + "-" + ctl.ScriptKey(hash) + "-" + metaKey(meta)
		set := meta
		if str(r, "builtinHash") != hash {
			set["builtinHash"], set["builtinContent"] = hash, b.Content
			if str(r, "content") == str(r, "builtinContent") || str(r, "content") == b.Content {
				set["content"], set["builtinChanged"] = b.Content, false
			} else {
				set["builtinChanged"] = true
			}
		}
		t := ctl.Target{Kind: "script", ID: id}
		if err := update(ctx, d, t, key, set); err != nil {
			return err
		}
	}
	return nil
}

// metaKey tells one set of a built-in's title, description and includes
// from another in a command id.
func metaKey(meta map[string]any) string {
	raw, _ := json.Marshal(meta)
	return ctl.ScriptKey(ctl.HashOf(raw))[7:23]
}
