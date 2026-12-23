package rest

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/SgtFlame/foundation/backend/features/metrics"
	"github.com/gin-gonic/gin"
)

// Requests as they are answered (forge 72b-2), by the route's pattern:
// an address no route has, as a scan sends, counts as "other".
var (
	requests     = metrics.Operation("axiom_request", "Requests answered over HTTP", "route")
	requestBytes = metrics.Counter("axiom_request_sent_bytes_total", "Bytes sent in answers over HTTP.", "route")
)

// measure counts an answered request. One that stays open by design (the
// live connection, a stream of events) is counted without its time, which
// says nothing about how fast Axiom is.
func measure(c *gin.Context, start time.Time, tenant uint64, step *metrics.Timing) {
	route := "other"
	if p := c.FullPath(); p != "" {
		route = c.Request.Method + " " + p
	}
	status := c.Writer.Status()
	outcome := "ok"
	if status >= 400 {
		outcome = strconv.Itoa(status/100) + "xx"
	}
	requestBytes.Add(float64(max(c.Writer.Size(), 0)), route)
	if c.IsWebsocket() || strings.HasPrefix(c.Writer.Header().Get("Content-Type"), "text/event-stream") {
		openRequests.Inc(route, outcome)
		step.Drop()
		return
	}
	requests.Done(start, tenant, outcome, route)
	step.End(outcome)
}

var openRequests = metrics.Counter("axiom_stream_total", "Requests that stayed open by design and have ended, such as live connections, by how they ended.", "route", "outcome")

// Recovery answers a request whose handler panicked with 500, and counts
// and logs the panic, in place of gin's, which prints it.
func Recovery() gin.HandlerFunc {
	return func(c *gin.Context) {
		defer func() {
			r := recover()
			if r == nil {
				return
			}
			if err, ok := r.(error); ok && err == http.ErrAbortHandler {
				c.Abort() // the way to give up on an answer half sent
				return
			}
			metrics.Panicked(c.Request.Context(), "request", c.Request.Method+" "+c.FullPath(), r)
			c.AbortWithStatus(http.StatusInternalServerError)
		}()
		c.Next()
	}
}
