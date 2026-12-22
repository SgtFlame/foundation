package impl

import (
	"sync"

	"github.com/SgtFlame/foundation/backend/features/metrics"
)

// Live connections (forge 72b-2): one for each open browser tab.
var (
	openConns    = metrics.Gauge("axiom_live_connections", "Live connections open now, one for each browser tab, of members and guests (type).", "type")
	openPeople   = metrics.Gauge("axiom_live_people", "People with a live connection to this process now, members and guests (type).", "type")
	connects     = metrics.Counter("axiom_live_connects_total", "Live connections made. Many more than people arriving means that connections break and are made again.", "type")
	droppedConns = metrics.Counter("axiom_live_dropped_total", "Live connections dropped because the browser took its messages too slowly.")
	frames       = metrics.Counter("axiom_live_frames_total", "Messages over live connections, in and out (type).", "type")
	frameBytes   = metrics.Counter("axiom_live_bytes_total", "Bytes of messages over live connections, in and out (type).", "type")
)

func passed(way string, bytes int) {
	frames.Inc(way)
	frameBytes.Add(float64(bytes), way)
}

// people is how many connections each person has here.
var people = struct {
	sync.Mutex
	n map[uint64]int
}{n: map[uint64]int{}}

// measured counts the connection as open until what it returns runs.
func (c *conn) measured() (closed func()) {
	kind, user := "member", c.args.Principal.UserID
	if c.guests != nil {
		kind = "guest"
	}
	connects.Inc(kind)
	openConns.Add(1, kind)
	people.Lock()
	defer people.Unlock()
	if people.n[user]++; people.n[user] == 1 {
		openPeople.Add(1, kind)
	}
	return func() {
		openConns.Add(-1, kind)
		people.Lock()
		defer people.Unlock()
		if people.n[user]--; people.n[user] == 0 {
			delete(people.n, user)
			openPeople.Add(-1, kind)
		}
	}
}
