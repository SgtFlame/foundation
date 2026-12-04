package data

import (
	"encoding/json"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/live"
	"github.com/SgtFlame/foundation/backend/features/records"
)

// Batch decides several record writes for one command (forge 45a's
// form.submit), as record.upsert does: each write reads what the writes
// before it decided (an autoNumber counter, a record made earlier in the
// batch) through an overlay of the projections, and every event commits
// together with the command or none does. Writes may run as another
// principal than the command's sender (As).
type Batch struct {
	d      live.Decision
	deps   Deps
	Events []live.NewEvent
	folded int
	over   interface {
		Apply(live.Event, func(string, live.Target) (json.RawMessage, error)) error
		Get(string, string) (json.RawMessage, bool)
	}
}

// NewBatch starts a batch of writes inside the decision d.
func NewBatch(d live.Decision, deps Deps) *Batch {
	b := &Batch{d: d, deps: deps}
	if d.Read != nil && deps.Bus != nil {
		b.over = deps.Bus.NewOverlay()
	}
	return b
}

// As runs the batch's next writes and matches as p.
func (b *Batch) As(p features.Principal) *Batch {
	b.d.ServiceArgs.Principal = p
	return b
}

func (b *Batch) decision() live.Decision {
	sub := b.d
	read := b.d.Read
	if read == nil || b.over == nil {
		return sub
	}
	sub.Read = func(projection string, t live.Target) (json.RawMessage, error) {
		for ; b.folded < len(b.Events); b.folded++ {
			ne := b.Events[b.folded]
			ev := live.Event{Type: ne.Type, Target: *ne.Target, UserID: b.d.Principal.UserID, TenantID: b.d.Principal.TenantID, Time: time.Now().UTC()}
			ev.Data, _ = json.Marshal(ne.Data)
			if err := b.over.Apply(ev, read); err != nil {
				return nil, err
			}
		}
		if v, ok := b.over.Get(projection, t.Key()); ok {
			return v, nil
		}
		return read(projection, t)
	}
	return sub
}

// Write decides record command typ (record.create, update, …) on record
// id, as Write does, and adds its events to the batch; it returns the
// record's id (a new one for a create without an id).
func (b *Batch) Write(typ, id string, args json.RawMessage) (string, []live.Problem) {
	events, id, problems := Write(b.decision(), b.deps, typ, id, args)
	if problems != nil {
		return id, problems
	}
	b.Events = append(b.Events, events...)
	return id, nil
}

// Upsert creates a record of e from values, or, with match, updates the
// oldest record the batch's principal can read whose match field holds
// values[match], setting only the given fields; it returns the record's id.
func (b *Batch) Upsert(e records.EntityType, match string, values map[string]json.RawMessage) (string, []live.Problem) {
	if match != "" {
		groups, problems := groupRows(e, match, []map[string]json.RawMessage{values})
		if problems != nil {
			return "", problems
		}
		found, problems := findMatches(b.d, b.deps, e, match, groups)
		if problems != nil {
			return "", problems
		}
		if id, ok := found[groups[0].key]; ok {
			args, _ := json.Marshal(map[string]any{"entity": e.ID, "set": values})
			return b.Write("record.update", id, args)
		}
	}
	args, _ := json.Marshal(map[string]any{"entity": e.ID, "values": values})
	return b.Write("record.create", "", args)
}
