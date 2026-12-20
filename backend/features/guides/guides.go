// Package guides holds guides as definitions (forge 170k-2, changing 96a):
// a guide is a series of steps that teach a task in the workbench, each
// pointing at an anchor (forge 170k-1), saying something, narrating it,
// and waiting until the learner has done it. A guide is an aggregate on
// the def stream (target type guide, projector guides.guide), changed only
// by guide.* commands, each an op with its inverse, and read by
// guide.describe, guide.list and guide.check; guide.publish commits the
// version the player (170k-3) and guided lessons (170k-7) play.
//
// Axiom's own guides live in the global tenant (2), which every tenant's
// members read (global: true); a tenant's own guides live in the tenant.
package guides

import (
	"context"
	"io"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/live"
	"github.com/SgtFlame/foundation/backend/features/records"
	"github.com/SgtFlame/foundation/backend/features/speech"
	"github.com/SgtFlame/foundation/backend/features/text/ssml"
)

const source = "guides"

const (
	// TargetType is a guide's target type on the def stream.
	TargetType = "guide"
	// Projector folds each guide, keyed guide.<id>.
	Projector = "guides.guide"
)

// Limits of a guide.
const (
	MaxTitle = 120
	MaxSay   = 1000
	MaxSteps = 100
	MaxCues  = 20
	MaxText  = 2000
)

// Do is what a step asks the learner to do.
var Do = []string{"open", "click", "drag", "connect", "dock", "maximize", "type", "choose", "wait", "read"}

// Shows are what a cue shows.
var Shows = []string{"callout", "pointer", "spotlight", "arrow", "highlight", "caption"}

// UntilKinds are the conditions a step waits on.
var UntilKinds = []string{"next", "tabOpen", "tabDocked", "maximized", "command", "field", "shown"}

// Guide is a guide's draft as the projection keeps it.
type Guide struct {
	ID          string     `json:"id"`
	Title       string     `json:"title"`
	Description string     `json:"description,omitempty"`
	Voice       string     `json:"voice,omitempty"`
	Steps       []Step     `json:"steps"`
	Rev         int        `json:"rev"`
	Published   *Published `json:"published,omitempty"`
	Deleted     bool       `json:"deleted,omitempty"`
	CreatedAt   time.Time  `json:"createdAt"`
	UpdatedAt   time.Time  `json:"updatedAt"`
}

// Content is what a guide says, without its bookkeeping: what guide.import
// takes and a published version keeps.
type Content struct {
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	Voice       string `json:"voice,omitempty"`
	Steps       []Step `json:"steps"`
}

// Published is a guide's last published version.
type Published struct {
	Version     int       `json:"version"`
	Rev         int       `json:"rev"`
	Content     Content   `json:"content"`
	PublishedAt time.Time `json:"publishedAt"`
}

// Step is one thing the learner does.
type Step struct {
	ID     string `json:"id"`
	Title  string `json:"title,omitempty"`
	Do     string `json:"do"`
	Anchor string `json:"anchor,omitempty"`
	// To is a drag's or dock's target anchor, or a connect's second pin.
	To string `json:"to,omitempty"`
	// Text is what a type step types, or the option a choose step picks.
	Text  string `json:"text,omitempty"`
	Until *Until `json:"until,omitempty"`
	// Say is the callout's text (short Markdown).
	Say       string          `json:"say,omitempty"`
	Narration *ssml.Narration `json:"narration,omitempty"`
	Cues      []Cue           `json:"cues,omitempty"`
	// Clips are the narration's audio by segment id (forge 170k-5).
	Clips map[string]Clip `json:"clips,omitempty"`
}

// Until is what the learner must make true for a step to end:
//
//	next                       the learner presses Next (a read step)
//	tabOpen {tab}              a tab of a kind is open
//	tabDocked {tab, tabset, side?}  the tab sits in tabset, or beside it on side
//	maximized {tabset}         the tabset is maximized
//	command {command, args?}   a command of the type was sent (args a subset)
//	field {anchor, value?}     the field holds value, or anything
//	shown {anchor}             the anchor is on the page (a dialog opened)
type Until struct {
	Kind    string         `json:"kind"`
	Tab     string         `json:"tab,omitempty"`
	Tabset  string         `json:"tabset,omitempty"`
	Side    string         `json:"side,omitempty"`
	Command string         `json:"command,omitempty"`
	Args    map[string]any `json:"args,omitempty"`
	Anchor  string         `json:"anchor,omitempty"`
	// Value is what a field holds; empty when given is an emptied field
	// (a message box after sending), while none is any value at all.
	Value *string `json:"value,omitempty"`
}

// Cue is something a step shows at a moment of its narration.
type Cue struct {
	ID     string `json:"id"`
	At     At     `json:"at"`
	Show   string `json:"show"`
	Anchor string `json:"anchor,omitempty"` // the step's own when empty
	Until  *At    `json:"until,omitempty"`  // to the step's end when nil
}

// At is a moment of a step's narration: a time from its start, or a
// segment's start.
type At struct {
	Ms      int    `json:"ms,omitempty"`
	Segment string `json:"segment,omitempty"`
}

// Resource is where guides are checked: the tenant.
func Resource(p features.Principal) string { return authz.Tenant(p) }

// ContributeAccess declares the guide resource type.
func ContributeAccess(reg *extensions.Registry) {
	authz.ResourceTypes.Register(reg, authz.ResourceType{
		Descriptor: extensions.Descriptor{ID: "guide", Source: source, Order: 62}, Title: "Guides", Parent: "tenant",
		Actions: []authz.Action{
			{Name: "read", Title: "See guides and play them", Class: authz.ClassRead},
			{Name: "write", Title: "Make and change guide drafts", Class: authz.ClassWrite},
			{Name: "publish", Title: "Publish guides, so lessons play the new version", Class: authz.ClassWrite},
		},
	})
}

// Contribute registers the guide family: its projector, commands and
// queries. catalog is late bound (the registry is finished later).
func Contribute(reg *extensions.Registry, deps func() Deps) {
	contributeCommands(reg, deps)
	contributeQueries(reg, deps)
}

// Deps are what guides need from the server, made after the registry.
type Deps struct {
	// Store reads guides (made ids that are not taken, the queries).
	Store live.Store
	// Command tells whether a command type exists for an until, beyond
	// the registry's own (an installed app's <appId>.<name>); nil is none.
	Command func(args features.ServiceArgs, name string) bool
	// Files keeps narration clips (forge 170k-5); nil in tests, where a
	// clip's file is not checked.
	Files ClipFiles
	// Speak speaks a segment (speech.Synthesize on the tenant's text to
	// speech connection); nil when there is none.
	Speak func(args features.ServiceArgs, a speech.SynthesizeArgs) (speech.Synthesized, *connectors.Error)
	// Send sends a command as args' principal (guide.setClip from the
	// narrate job and guide.record).
	Send func(args features.ServiceArgs, command, target string, a any) error
	// Voices lists the voices of the tenant's text to speech connection
	// (forge 170k-6, the Lesson editor's voice picker); nil when there is
	// none.
	Voices func(args features.ServiceArgs, language string) (speech.Voices, *connectors.Error)
	// LessonGuide gives the guide a guided lesson names, when the
	// principal may read that lesson (a published post of a lessons
	// channel, forge 170k-7): how a guest, who holds no guide.read, plays
	// a lesson's guide; nil when there are no lessons.
	LessonGuide func(args features.ServiceArgs, lesson string) (string, bool)
	// Outbox makes sure the def area's outbox is followed before a command
	// enqueues narration jobs (jobs.Runner.Outbox); nil in tests.
	Outbox func(args features.ServiceArgs, area live.Area) error
}

// ClipFiles is the file store narration clips are kept in (the records'
// files, FILES_<tenant>).
type ClipFiles interface {
	Uploader(ctx context.Context, tenant uint64, id string) (user uint64, ok bool, err error)
	Put(ctx context.Context, tenant, user uint64, name, contentType string, r io.Reader, max int64) (records.FileRef, error)
	Open(ctx context.Context, tenant uint64, id string) (io.ReadCloser, records.FileRef, bool, error)
}
