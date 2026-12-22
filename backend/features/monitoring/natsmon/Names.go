package natsmon

import (
	"regexp"
	"strings"

	"github.com/SgtFlame/foundation/backend/features/live/natsd"
)

// Kinds of stream, by what is in them.
const (
	KindEvents      = "events"      // every change, an area each
	KindProjections = "projections" // what the changes add up to
	KindJobs        = "jobs"
	KindConnectors  = "connectors"
	KindActivity    = "activity"
	KindFiles       = "files"
	KindPush        = "push"
	KindControl     = "control" // machines, scripts, leases
	KindState       = "state"   // every other bucket: presence, sessions, rate limits
)

// Kinds of consumer.
const (
	ConsumerProjector = "projector"
	ConsumerFollower  = "follower"
	ConsumerQueue     = "queue"
	ConsumerTrigger   = "trigger"
	ConsumerOther     = "consumer"
)

var (
	areas = map[string]string{"def": "Definitions", "rec": "Records", "jobs": "Jobs", "ws": "Workspaces", "game": "Games"}
	// a description's note of the part that made it says nothing to a person
	partNote = regexp.MustCompile(`\s*\(forge [^)]*\)`)
)

// Describe says whose a stream is, what kind it is and what to call it.
// about is the stream's own description, given where it is made.
func Describe(stream, about string) (tenant uint64, kind, title string) {
	tenant, _ = natsd.TenantOfName(stream)
	about = partNote.ReplaceAllString(about, "")
	name := stream
	bucket := false
	for _, p := range []string{"KV_", "OBJ_"} {
		if s, ok := strings.CutPrefix(name, p); ok {
			name, bucket = s, true
		}
	}
	first, rest, _ := strings.Cut(name, "_")
	if tenant != 0 {
		_, rest, _ = strings.Cut(rest, "_")
	}
	switch {
	case strings.HasPrefix(stream, "OBJ_FILES_"):
		return tenant, KindFiles, "Files"
	case first == "EVT" && tenant != 0:
		if app, ok := strings.CutPrefix(rest, "app_"); ok {
			return tenant, KindEvents, "App " + app
		}
		if t := areas[rest]; t != "" {
			return tenant, KindEvents, t
		}
		return tenant, KindEvents, rest
	case first == "PRJ" && bucket:
		if about == "" || strings.HasPrefix(about, "Kept beside") {
			about = strings.ReplaceAll(rest, "_", ".")
		}
		return tenant, KindProjections, about
	case first == "JOBS":
		return tenant, KindJobs, "Jobs"
	case first == "CX":
		return tenant, KindConnectors, "Connector events"
	case first == "ACT":
		return tenant, KindActivity, "Recent activity"
	case stream == "PUSH":
		return tenant, KindPush, "Pushes to browsers"
	case first == "CTL" || first == "ctl" || first == "mon":
		kind = KindControl
	case first == "cx":
		kind = KindConnectors
	case first == "BUS" && !bucket:
		kind = KindEvents
	default:
		kind = KindState
	}
	// a bucket's description may say more after a colon: its keys
	title, _, _ = strings.Cut(about, ":")
	if title == "" {
		title = name
	}
	return tenant, kind, title
}

// DescribeConsumer says what kind of consumer it is and what to call it.
func DescribeConsumer(name string) (kind, title string) {
	for _, p := range []struct{ prefix, kind string }{
		{"prj_", ConsumerProjector}, {"fol_", ConsumerFollower}, {"run_", ConsumerQueue}, {"trg_", ConsumerTrigger},
	} {
		if s, ok := strings.CutPrefix(name, p.prefix); ok {
			if p.kind == ConsumerProjector || p.kind == ConsumerFollower {
				s = strings.ReplaceAll(s, "_", ".")
			}
			return p.kind, s
		}
	}
	return ConsumerOther, name
}
