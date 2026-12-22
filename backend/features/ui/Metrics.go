package ui

import "github.com/SgtFlame/foundation/backend/features/metrics"

// Pages as people use them (forge 72b-2), by the app they belong to.
var (
	pages     = metrics.Operation("axiom_page", "Pages opened, timed to their first content", "app")
	openPages = metrics.Gauge("axiom_page_open", "Pages open now.", "app")
	screens   = metrics.Counter("axiom_page_screens_total", "Pages opened, by the kind of screen (type).", "type")
	events    = metrics.Operation("axiom_page_event", "Clicks and entries handled by pages", "app")
	renders   = metrics.Histogram("axiom_page_render_seconds", "How long drawing a page, or the parts of it that changed, took.", "app")
)
