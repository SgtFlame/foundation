// Package steps keeps what requests did, step by step, when they are worth
// a look (forge 72e-1, documentation/Monitoring.md): the settings that say
// which, their storing in VictoriaLogs, and the live queries that read them
// back, monitoring.trace and monitoring.slowest.
package steps

import (
	"encoding/json"
	"time"

	"github.com/SgtFlame/foundation/backend/features/config"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/metrics"
)

// SettingsID is the settings section's.
const SettingsID = "monitoring"

// Settings are the monitoring section.
type Settings struct {
	Enabled bool `json:"enabled"`
	// Slow is how many seconds each kind of request may take.
	Slow map[string]float64 `json:"slow"`
	// OneIn keeps one request in so many, however fast; 0 none.
	OneIn int `json:"oneIn"`
}

// Keeping are the settings as the keeper takes them.
func (s Settings) Keeping() metrics.Keeping {
	k := metrics.Keeping{Slow: map[string]time.Duration{}, Otherwise: time.Second, OneIn: uint64(max(s.OneIn, 0))}
	for kind, seconds := range s.Slow {
		k.Slow[kind] = time.Duration(seconds * float64(time.Second))
	}
	return k
}

// ContributeSettings registers the section.
func ContributeSettings(reg *extensions.Registry) {
	config.Sections.Register(reg, config.Section{
		Descriptor:  extensions.Descriptor{ID: SettingsID, Order: 905, Source: "monitoring"},
		Title:       "Slow requests",
		Description: "Which requests are kept step by step, to see where their time went. Kept are those slower than the times here, those that failed, those of a person with full logging on, and one in so many of the rest. They are stored with the logs, so nothing is kept where logs are not. They never hold what a person wrote.",
		Category:    []string{"System"},
		Scopes:      []string{"app"},
		Schema:      json.RawMessage(schema),
		Defaults:    json.RawMessage(defaults),
		Version:     1,
	})
}

const schema = `{
  "type": "object",
  "properties": {
    "enabled": {"type": "boolean", "title": "Keep slow requests step by step"},
    "slow": {
      "type": "object",
      "title": "Slow is longer than",
      "properties": {
        "page": {"type": "number", "title": "Opening a page", "min": 0, "unit": "seconds"},
        "event": {"type": "number", "title": "A click on a page", "min": 0, "unit": "seconds"},
        "command": {"type": "number", "title": "A change", "min": 0, "unit": "seconds"},
        "query": {"type": "number", "title": "The first answer to a question", "min": 0, "unit": "seconds"},
        "request": {"type": "number", "title": "A web request", "min": 0, "unit": "seconds"},
        "service": {"type": "number", "title": "A service's part in one", "min": 0, "unit": "seconds"},
        "call": {"type": "number", "title": "A chat message or another long answer", "min": 0, "unit": "seconds"},
        "job": {"type": "number", "title": "A job", "min": 0, "unit": "seconds"},
        "fold": {"type": "number", "title": "Showing a change to everyone", "min": 0, "unit": "seconds"},
        "follower": {"type": "number", "title": "What follows a change", "min": 0, "unit": "seconds"}
      }
    },
    "oneIn": {"type": "integer", "title": "Also keep one request in", "description": "However fast it was, for a picture of an ordinary one; 0 for none.", "min": 0, "max": 1000000}
  }
}`

const defaults = `{
  "enabled": true,
  "slow": {"page": 1, "event": 1, "command": 1, "query": 1, "request": 1, "service": 1, "call": 30, "job": 60, "fold": 1, "follower": 5},
  "oneIn": 200
}`
