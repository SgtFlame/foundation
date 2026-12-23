package steps

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/SgtFlame/foundation/backend/features/logs/services/logsservice"
	"github.com/SgtFlame/foundation/backend/features/metrics"
)

// Row is a step or a log record of a request as it is drawn, in the order
// of the tree: a step, then what it caused.
type Row struct {
	ID    string `json:"id"`
	Depth int    `json:"depth"`
	// Kind is the step's, or "log".
	Kind    string `json:"kind"`
	Name    string `json:"name"`
	Outcome string `json:"outcome,omitempty"` // a step's
	Level   string `json:"level,omitempty"`   // a log record's
	Where   string `json:"where"`             // the process
	// Offset is when it began after the request did, Took how long it
	// worked, Span how long after its beginning it was over, and Own what
	// no step under it accounts for, all in milliseconds.
	Offset float64 `json:"offset"`
	Took   float64 `json:"took"`
	Span   float64 `json:"span"`
	Own    float64 `json:"own"`
	// Count is how many short ones are told as one.
	Count int `json:"count,omitempty"`
	// Main marks the steps that the request waited for, one after the
	// other: what to make faster.
	Main bool `json:"main,omitempty"`
	// Later marks work that the request caused and nobody waited for.
	Later bool `json:"later,omitempty"`
}

// Trace is a request step by step.
type Trace struct {
	Trace string `json:"trace"`
	// Away says why there is nothing to show.
	Away string `json:"away"`
	// At is when it began, in Unix milliseconds; Took how long it was
	// waited for, and All until its last work was over, in milliseconds.
	At   int64   `json:"at"`
	Took float64 `json:"took"`
	All  float64 `json:"all"`
	// Until is when its answer was there, in milliseconds after At.
	Until float64 `json:"until"`
	// Name is what was asked, and Most the step waited for that
	// itself took the longest.
	Name  string `json:"name"`
	Most  string `json:"most"`
	Count int    `json:"count"` // steps, the short ones told together counted each
	Left  int    `json:"left"`  // steps left out of a request with too many
	Rows  []Row  `json:"rows"`
}

type node struct {
	Row
	parent     string
	whole      bool
	start, end float64 // ms from the first
	kids       []*node
	up         *node
}

func number(s string) float64 { v, _ := strconv.ParseFloat(s, 64); return v }

// TreeOf puts a request's records in order.
func TreeOf(trace string, rows []logsservice.Row) Trace {
	out := Trace{Trace: trace, Rows: []Row{}}
	type timed struct {
		at  time.Time
		row logsservice.Row
	}
	var all []timed
	for _, r := range rows {
		if at, err := time.Parse(time.RFC3339Nano, r["_time"]); err == nil {
			all = append(all, timed{at, r})
		}
	}
	slices.SortStableFunc(all, func(a, b timed) int { return a.at.Compare(b.at) })
	byID := map[string]*node{}
	var steps, logs []*node
	var first time.Time
	for _, t := range all {
		if t.row["domain"] == "step" && t.row["step.id"] != "" {
			first = t.at
			break
		}
	}
	if first.IsZero() {
		out.Away = "Nothing was kept of this request step by step. Kept are those that were slow or failed, and a few of the others."
		return out
	}
	out.At = first.UnixMilli()
	for _, t := range all {
		r := t.row
		at := float64(t.at.Sub(first).Microseconds()) / 1000
		n := &node{start: at, end: at}
		n.Offset, n.Where = at, r["instance"]
		if r["domain"] != "step" || r["step.id"] == "" {
			n.Kind, n.Name, n.Level = "log", r["_msg"], r["level"]
			n.ID = fmt.Sprintf("log-%d", len(logs))
			logs = append(logs, n)
			continue
		}
		n.ID = r["step.id"]
		if byID[n.ID] != nil {
			continue
		}
		n.Kind, n.Name, n.Outcome = r["step.kind"], r["step.name"], r["step.outcome"]
		n.parent, n.whole = r["step.parent"], r["step.whole"] == "true"
		n.Took = number(r["durationMs"])
		n.Span = n.Took
		if c := number(r["step.count"]); c > 1 {
			n.Count = int(c)
			n.Span = max(number(r["step.spanMs"]), 0)
		}
		n.end = n.start + n.Span
		out.Count += max(n.Count, 1)
		out.Left += int(number(r["step.left"]))
		byID[n.ID] = n
		steps = append(steps, n)
	}
	var tops []*node
	for _, n := range steps {
		if p := byID[n.parent]; p != nil && p != n {
			n.up = p
			p.kids = append(p.kids, n)
		} else {
			tops = append(tops, n)
		}
	}
	if len(tops) == 0 { // a circle, which no request makes
		tops = steps[:1]
		tops[0].up = nil
	}
	// What was waited for: the longest of what somebody asked, or of what
	// there is when all of it was done afterwards
	main := tops[0]
	for _, n := range tops {
		if asked := n.whole && !afterwards(n); asked && (afterwards(main) || n.Took > main.Took) {
			main = n
		}
	}
	for _, n := range steps {
		// A part that was over after its cause was did not hold it up
		n.Later = n.whole && (n.up == nil && n != main && (afterwards(n) || n.end > main.end+1) || n.up != nil && n.end > n.up.end+1)
	}
	mark(main, main.end)
	out.Took, out.Until, out.Name = main.Took, main.end, main.Kind+" "+main.Name
	most := main
	for _, n := range steps {
		n.Own = own(n)
		out.All = max(out.All, n.end)
		// Work that ran beside what was waited for held nobody up
		if n.Main && n.Own > most.Own {
			most = n
		}
	}
	if most.Took > 0 {
		out.Most = most.ID
	}
	// A log record belongs to the shortest step it was written in
	for _, l := range logs {
		var in *node
		for _, n := range steps {
			if n.Where == l.Where && n.Count == 0 && n.start <= l.start && l.start <= n.end && (in == nil || n.Span <= in.Span) {
				in = n
			}
		}
		if in == nil {
			tops = append(tops, l)
			continue
		}
		in.kids = append(in.kids, l)
	}
	seen := map[*node]bool{}
	var walk func(ns []*node, depth int)
	walk = func(ns []*node, depth int) {
		slices.SortStableFunc(ns, func(a, b *node) int { return cmp.Compare(a.start, b.start) })
		for _, n := range ns {
			if seen[n] {
				continue
			}
			seen[n] = true
			n.Depth = depth
			out.Rows = append(out.Rows, n.Row)
			walk(n.kids, depth+1)
		}
	}
	walk(tops, 0)
	return out
}

// afterwards tells whether n is work that nobody waits for by its kind.
func afterwards(n *node) bool {
	return !n.whole || n.Kind == metrics.KindFold || n.Kind == metrics.KindFollower || n.Kind == metrics.KindJob
}

// mark marks what n waited for, from until back to its beginning: the step
// under it that was over last, then the one over before that one began.
func mark(n *node, until float64) {
	if n.Main {
		return
	}
	n.Main = true
	kids := slices.Clone(n.kids)
	slices.SortFunc(kids, func(a, b *node) int { return cmp.Compare(b.end, a.end) })
	for _, k := range kids {
		// Several told together count when they fill most of their time;
		// those spread thin over it are not what was waited for
		if k.Later || k.Count > 1 && k.Took < k.Span/2 || k.end > until+0.5 {
			continue
		}
		mark(k, k.end)
		until = k.start
	}
}

// own is the time of n that no step under it accounts for.
func own(n *node) float64 {
	if n.Count > 1 {
		return min(n.Took, n.Span) // some ran beside each other
	}
	kids := slices.Clone(n.kids)
	slices.SortFunc(kids, func(a, b *node) int { return cmp.Compare(a.start, b.start) })
	covered, to, together := 0.0, n.start, 0.0
	for _, k := range kids {
		if k.Count > 1 { // spread over their span: their sum is what counts
			together += k.Took
			continue
		}
		if from, end := max(k.start, to), min(k.end, n.end); end > from {
			covered += end - from
			to = end
		}
	}
	return max(n.Took-covered-together, 0)
}

// validTrace is what a trace may be, as the request middleware has it.
func validTrace(s string) bool {
	return len(s) >= 8 && len(s) <= 64 && !strings.ContainsFunc(s, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_')
	})
}
