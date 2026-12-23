package data

import (
	"encoding/json"
	"strings"

	"github.com/SgtFlame/foundation/backend/features/live"
)

// Concerns says whether a changed record may change what a query answered.
// A nil one says so of every record.
type Concerns func(e *live.Entry) bool

func (c Concerns) of(e *live.Entry) bool { return c == nil || c(e) }

// concerns is the Concerns of an answer: the records it shows or expands
// concern it whatever became of them, and so does any that matches the
// filter now. One that neither was there nor matches cannot change it: of
// forty people reading a channel, each marking it as read, a person's list
// of channels asks for their own marks alone, and ran again for everyone's
// (forge 72f-2). The read rule is not asked, since what it lets someone see
// may hang on more than the record. An answer cut short holds too little to
// tell, so everything of its type concerns it.
func (p *planned) concerns(res Result, rows []row) Concerns {
	cut := res.Next != "" || !res.Plan.Complete
	shown := map[string]bool{}
	for _, r := range rows {
		shown[Key(p.e.ID, r.id)] = true
		for _, x := range p.expand {
			for _, id := range relatedIDs(x.field, r.record[x.field.ID]) {
				shown[Key(x.target, id)] = true
			}
		}
	}
	return func(e *live.Entry) bool {
		if shown[e.Key] {
			return true
		}
		if !strings.HasPrefix(e.Key, p.e.ID+".") {
			return false // of a type it only expands to
		}
		if cut {
			return true
		}
		if e.Deleted {
			return false
		}
		var r Record
		return json.Unmarshal(e.Value.Value, &r) != nil || p.filter.match(r)
	}
}
