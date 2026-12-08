// Package approvalsapp is the approvals library app (forge 66b): asking
// people to approve a content item, social post or Docs page as it is now.
// A request (apprRequest) holds the subject's version and the text the
// approvers see; each approver's verdict is an apprDecision, folded into the
// request by the onDecision trigger as the app (any or all approvers). An
// edit after asking marks the request stale (the change triggers), and the
// gate (fn-approvals-gate) passes a subject only while its latest request is
// approved and its text is unchanged. Its definitions are kept as JSON
// under files/, laid out as a sample app is; gtm and docs are optional.
// Forge seeds it into every tenant after clients.
package approvalsapp

import (
	"embed"
	"encoding/json"
	"io/fs"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/SgtFlame/foundation/backend/features/apps"
	"github.com/SgtFlame/foundation/backend/features/cognition"
	"github.com/SgtFlame/foundation/backend/features/logging"
	"github.com/SgtFlame/foundation/backend/features/records"
)

// AppID is the approvals library app's id.
const AppID = "approvals"

// The app's entity types.
const (
	EntityRequest  = "apprRequest"
	EntityDecision = "apprDecision"
)

var log = logging.In("approvals")

//go:embed files
var embedded embed.FS

// Files are the app's definitions: app.json, entities/*.json and
// graphs/*.json, as Forge's starter.LoadDir reads a sample app.
var Files fs.FS = mustSub(embedded, "files")

func mustSub(f fs.FS, dir string) fs.FS {
	s, err := fs.Sub(f, dir)
	if err != nil {
		panic(err)
	}
	return s
}

// Document is the app as an export document (version 1), for importing it
// with appservice as controlplane.SeedApp does.
func Document() (apps.Document, error) {
	d := apps.Document{Format: apps.DocumentFormat, App: AppID, Version: 1, ExportedAt: time.Now().UTC()}
	raw, err := fs.ReadFile(Files, "app.json")
	if err != nil {
		return d, log.Wrap(err)
	}
	if err := json.Unmarshal(raw, &d.Manifest); err != nil {
		return d, log.Wrapf(err, "app.json")
	}
	for _, n := range names("entities") {
		var e records.EntityType
		if err := read(path.Join("entities", n), &e); err != nil {
			return d, err
		}
		e.ID, e.Version = strings.TrimSuffix(n, ".json"), 1
		d.Parts.Entities = append(d.Parts.Entities, apps.EntityPart{ID: e.ID, Version: 1, Entity: e})
	}
	for _, n := range names("graphs") {
		var g cognition.Graph
		if err := read(path.Join("graphs", n), &g); err != nil {
			return d, err
		}
		d.Parts.Graphs = append(d.Parts.Graphs, apps.GraphPart{ID: g.ID, Version: 1, Graph: g})
	}
	return d, nil
}

func names(dir string) []string {
	entries, _ := fs.ReadDir(Files, dir)
	var out []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".json") {
			out = append(out, e.Name())
		}
	}
	sort.Strings(out)
	return out
}

func read(name string, v any) error {
	raw, err := fs.ReadFile(Files, name)
	if err != nil {
		return log.Wrap(err)
	}
	if err := json.Unmarshal(raw, v); err != nil {
		return log.Wrapf(err, "%s", name)
	}
	return nil
}
