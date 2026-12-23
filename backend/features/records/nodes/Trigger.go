package recordsnodes

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/cognition"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/live"
	livenodes "github.com/SgtFlame/foundation/backend/features/live/nodes"
	"github.com/SgtFlame/foundation/backend/features/records"
	"github.com/SgtFlame/foundation/backend/features/records/data"
)

// OnChanged is On record changed, the records' trigger event (forge 07a).
const OnChanged = "records.onChanged"

type onChangedConfig struct {
	Entity string   `json:"entity"`
	Events []string `json:"events,omitempty"`
	// OwnChanges starts it on the app's own changes too (forge 07i)
	OwnChanges bool `json:"ownChanges,omitempty"`
}

// changeEvents are the record events each change On record changed names
// starts on: a list-like field's items added or removed are an update.
// Conversions and recomputed values are the system's, not changes.
var changeEvents = map[string][]string{
	"created": {data.EventCreated},
	"updated": {data.EventUpdated, data.EventAdded, data.EventRemoved},
	"deleted": {data.EventDeleted},
}

// changeOf is the change a record event is.
func changeOf(event string) string {
	for change, events := range changeEvents {
		if slices.Contains(events, event) {
			return change
		}
	}
	return event
}

// contributeTrigger registers On record changed as a trigger event: a
// trigger starts on each create, update or delete of the entity type's
// records, and only on a type its app may read.
func contributeTrigger(reg *extensions.Registry, deps func() data.Deps) {
	livenodes.TriggerEvents.Register(reg, livenodes.TriggerEvent{
		Descriptor: extensions.Descriptor{ID: OnChanged, Source: source},
		Subjects: func(args features.ServiceArgs, _ string, config json.RawMessage) (live.Area, []string, error) {
			var c onChangedConfig
			if err := json.Unmarshal(config, &c); err != nil {
				return "", nil, fmt.Errorf("On record changed's config cannot be read: %v", err)
			}
			if !live.ValidToken(c.Entity) || c.Entity[0] == '_' {
				return "", nil, fmt.Errorf("On record changed needs an entity type, not %q", c.Entity)
			}
			resource := records.Resource(args.Principal, c.Entity)
			if err := authz.Check(args.Context(), args.Principal, "record.read", resource).Err("record.read", resource); err != nil {
				return "", nil, fmt.Errorf("the app may not read the records of %s, so a trigger cannot start on them", c.Entity)
			}
			changes := c.Events
			if len(changes) == 0 {
				changes = []string{"created", "updated", "deleted"}
			}
			var events []string
			for _, ch := range changes {
				evs, ok := changeEvents[ch]
				if !ok {
					return "", nil, fmt.Errorf("%q is not a change: created, updated or deleted", ch)
				}
				events = append(events, evs...)
			}
			return live.AreaRecords, livenodes.EventSubjects(args.Principal.TenantID, live.AreaRecords, c.Entity, events), nil
		},
		Own: func(config json.RawMessage) bool {
			var c onChangedConfig
			_ = json.Unmarshal(config, &c)
			return c.OwnChanges
		},
		// The record as the job's principal reads it when the job runs, once
		// the projection holds the change:
		// nothing once deleted or when its read rule hides it
		Inputs: func(args features.ServiceArgs, config json.RawMessage, e live.Event) (cognition.Values, error) {
			var c onChangedConfig
			_ = json.Unmarshal(config, &c)
			var change struct {
				Old    json.RawMessage `json:"old"`
				Values json.RawMessage `json:"values"`
			}
			_ = json.Unmarshal(e.Data, &change)
			var old, values map[string]any
			if len(change.Old) > 0 {
				old, _ = exactRecord(change.Old)
			}
			if len(change.Values) > 0 {
				values, _ = exactRecord(change.Values)
			}
			by := ""
			if e.UserID != 0 {
				by = strconv.FormatUint(e.UserID, 10)
			}
			out := cognition.Values{"event": changeOf(e.Type), "old": old, "values": values, "by": by, "record": nil, "id": e.Target.ID, "seq": strconv.FormatUint(e.Seq, 10)}
			if e.Type == data.EventDeleted {
				return out, nil
			}
			// The job may start before the projector folds its event: settle
			// first, or the record read is older than the change (forge 07i)
			d := deps()
			if d.Projections != nil {
				if err := d.Projections.Settle(args.Context(), args.Principal.TenantID, data.Projector); err != nil {
					return nil, err
				}
			}
			r, _, err := data.Get(args, d, e.Target.Type, e.Target.ID)
			if err != nil {
				return nil, err
			}
			if r != nil {
				raw, _ := json.Marshal(r)
				out["record"], _ = exactRecord(raw)
			}
			return out, nil
		},
	})
}

// exactRecord decodes a record keeping whole numbers past 2^53 (user ids in
// _createdBy and _updatedBy) exact, as text, since a float64 would change
// their last digits and string(record._createdBy) would name someone else
// (forge 26k-1); other numbers are float64, as before.
func exactRecord(raw json.RawMessage) (map[string]any, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var rec map[string]any
	if err := d.Decode(&rec); err != nil || rec == nil {
		return nil, err
	}
	return exactValue(rec).(map[string]any), nil
}

func exactValue(v any) any {
	switch t := v.(type) {
	case json.Number:
		if i, err := t.Int64(); err == nil && (i > 1<<53 || i < -(1<<53)) {
			return t.String()
		}
		f, _ := t.Float64()
		return f
	case map[string]any:
		for k, x := range t {
			t[k] = exactValue(x)
		}
		return t
	case []any:
		for i, x := range t {
			t[i] = exactValue(x)
		}
		return t
	}
	return v
}
