package recordsnodes

import (
	"bytes"
	"encoding/json"
	"fmt"

	"github.com/SgtFlame/foundation/backend/features/cognition"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/live"
	"github.com/SgtFlame/foundation/backend/features/live/nodes"
	"github.com/SgtFlame/foundation/backend/features/records/data"
	"github.com/SgtFlame/foundation/backend/features/records/entities"
)

// FollowID is the Follow relation node (forge 46a).
const FollowID = "records.follow"

// maxFollow bounds how many records one Follow relation reads.
const maxFollow = 500

// contributeFollow registers Follow relation: the records reached from one
// record through a relation field of its own type, again and again (a
// task's blockers and theirs, a page's ancestors), for a command that must
// refuse a cycle or a graph that needs a whole chain.
func contributeFollow(reg *extensions.Registry, deps func() data.Deps) {
	node(reg, 652, cognition.NodeType{
		Descriptor: extensions.Descriptor{ID: FollowID}, Title: "Follow relation", Volatile: true,
		Description: "Follows a relation field from a record to the records it names, and from those on, through records of the same entity type, as the run's principal reads them (a record a row rule hides is not followed): every record reached, nearest first, and, given To, the shortest path from From to To. For a command refusing a cycle (a task blocked by one that it blocks) or a graph that needs a chain of parents. Reads at most 500 records; a query graph runs again when one of them changes.",
		Example:     "Follow taskItem's blockedBy from the task to block it by, To the task itself: reached means blocking it would make a cycle, and path names it",
		Examples:    cognition.ConfigExample(FollowID, `{"entity":"taskItem","field":"blockedBy"}`),
		Tags:        []string{"relation", "chain", "cycle", "ancestors", "dependencies", "graph", "path", "walk"},
		Config: json.RawMessage(`{"type":"object","properties":{` + entityConfig + `,
  "field":{"type":"string","title":"Field","description":"The relation field to follow, to the same entity type (one or many)"}},"required":["entity","field"]}`),
		Pins: cognition.Pins{
			In: []cognition.Pin{cognition.DataPin("from", "From", "string", "The record to start from (not itself counted as reached unless a chain comes back to it)"),
				{ID: "to", Name: "To", Type: "string", Optional: true, Description: "A record to find a path to; the walk stops when it is reached"},
				{ID: "max", Name: "Max", Type: "number", Optional: true, Description: "The most records to read (500 when left out, at most 500)"}},
			Out: []cognition.Pin{cognition.DataPin("reached", "Reached", "bool", "Whether To was reached (false without To)"),
				cognition.DataPin("path", "Path", "json", "The ids from From to To, both included, when To was reached; else empty"),
				cognition.DataPin("pathRecords", "Path records", "json", "The records on the path, in its order (as Get record gives them; nothing for one the reader may not read), to name them"),
				cognition.DataPin("records", "Records", "json", "The ids reached, nearest first"),
				cognition.DataPin("complete", "Complete", "bool", "Whether the walk ended by itself, not by Max")},
		},
		Run: func(x *cognition.Exec, in cognition.Values) (cognition.Values, string, error) {
			var c struct{ Entity, Field string }
			if err := x.Config(&c); err != nil {
				return nil, "", err
			}
			if c.Entity == "" || c.Field == "" {
				return nil, "", fmt.Errorf("Follow relation needs an entity type and a field")
			}
			if err := mayRead(x, c.Entity); err != nil {
				return nil, "", err
			}
			from, _ := cognition.Get[string](in, "from")
			to, _ := cognition.Get[string](in, "to")
			limit := maxFollow
			if n, err := cognition.Get[float64](in, "max"); err == nil && n > 0 {
				limit = min(int(n), maxFollow)
			}
			d := deps().For(x.ServiceArgs)
			read := func(id string) (data.Record, error) {
				if q, ok := x.Host.(*livenodes.QueryHost); ok {
					q.Reads = append(q.Reads, livenodes.Read{Projector: data.Projector, Key: data.Key(c.Entity, id)})
				}
				if h, ok := x.Host.(*livenodes.CommandHost); ok && h.Decision != nil && h.Decision.Read != nil && h.Decision.Target.Area == live.AreaRecords {
					return data.GetFor(*h.Decision, d, c.Entity, id)
				}
				r, pos, err := data.Get(x.ServiceArgs, d, c.Entity, id)
				if q, ok := x.Host.(*livenodes.QueryHost); ok {
					q.Pos = q.Pos.Merge(pos)
				}
				return r, err
			}
			if q, ok := x.Host.(*livenodes.QueryHost); ok {
				q.Reads = append(q.Reads, livenodes.Read{Projector: entities.PublishedProjector, Key: entities.TargetType + "." + c.Entity})
			}
			got := map[string]data.Record{}
			res, err := Follow(from, to, limit, func(id string) ([]string, bool, error) {
				r, err := read(id)
				got[id] = r
				if err != nil || r == nil {
					return nil, r != nil, err
				}
				return RelationIDs(r[c.Field]), true, nil
			})
			if err != nil {
				return nil, "", err
			}
			path, pathRecords := []any{}, []any{}
			for _, id := range res.Path {
				path = append(path, id)
				r, ok := got[id]
				if !ok && id != "" {
					r, _ = read(id) // To itself, reached but never read
				}
				pathRecords = append(pathRecords, plain(r))
			}
			reached := []any{}
			for _, id := range res.Records {
				reached = append(reached, id)
			}
			return cognition.Values{"reached": res.Reached, "path": path, "pathRecords": pathRecords, "records": reached, "complete": res.Complete}, "", nil
		},
	})
}

// FollowResult is what Follow found.
type FollowResult struct {
	Reached  bool
	Path     []string
	Records  []string
	Complete bool
}

// Follow walks breadth first from from through next (a record's related
// ids, and whether it exists), reading at most limit records: every id
// reached, nearest first, and the shortest path to to when it is reached.
// from is itself reached only when a chain comes back to it.
func Follow(from, to string, limit int, next func(id string) ([]string, bool, error)) (FollowResult, error) {
	res := FollowResult{Complete: true}
	if from == "" {
		return res, nil
	}
	parent := map[string]string{}
	seen := map[string]bool{}
	queue := []string{from}
	reads := 0
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		if reads >= limit {
			res.Complete = false
			break
		}
		reads++
		ids, ok, err := next(id)
		if err != nil {
			return res, err
		}
		if !ok {
			continue
		}
		for _, n := range ids {
			if n == "" || seen[n] {
				continue
			}
			seen[n] = true
			parent[n] = id
			res.Records = append(res.Records, n)
			if to != "" && n == to {
				res.Reached = true
				res.Path = pathTo(parent, from, to)
				return res, nil
			}
			if n != from {
				queue = append(queue, n)
			}
		}
	}
	return res, nil
}

func pathTo(parent map[string]string, from, to string) []string {
	path := []string{to}
	for cur := to; ; {
		p := parent[cur]
		path = append(path, p)
		if p == from {
			break
		}
		cur = p
	}
	for i, j := 0, len(path)-1; i < j; i, j = i+1, j-1 {
		path[i], path[j] = path[j], path[i]
	}
	return path
}

// RelationIDs reads a relation field's value (an id, or a list of them, as
// text or numbers) as ids.
func RelationIDs(raw json.RawMessage) []string {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var v any
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if err := d.Decode(&v); err != nil {
		return nil
	}
	var out []string
	add := func(x any) {
		switch t := x.(type) {
		case string:
			if t != "" {
				out = append(out, t)
			}
		case json.Number:
			out = append(out, t.String())
		case map[string]any: // an expanded record
			if id, ok := t["_id"].(string); ok && id != "" {
				out = append(out, id)
			}
		}
	}
	if list, ok := v.([]any); ok {
		for _, x := range list {
			add(x)
		}
	} else {
		add(v)
	}
	return out
}
