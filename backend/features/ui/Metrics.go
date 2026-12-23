package ui

import (
	"sync"

	"github.com/SgtFlame/foundation/backend/features/metrics"
)

// Pages as people use them (forge 72b-2), by the app they belong to.
var (
	pages     = metrics.Operation("axiom_page", "Pages opened, timed to their first content", "app")
	openPages = metrics.Gauge("axiom_page_open", "Pages open now.", "app")
	screens   = metrics.Counter("axiom_page_screens_total", "Pages opened, by the kind of screen (type).", "type")
	events    = metrics.Operation("axiom_page_event", "Clicks and entries handled by pages", "app")
	renders   = metrics.Histogram("axiom_page_render_seconds", "How long drawing a page, or the parts of it that changed, took.", "app")
)

// opened are the apps whose pages this process has opened.
var opened sync.Map

// Opened tells whether this process has opened a page of an app, so that
// its id is a label the figures have already (forge 72e-2).
func Opened(app string) bool {
	_, ok := opened.Load(app)
	return ok
}
