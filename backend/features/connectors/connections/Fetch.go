package connections

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/nats-io/nats.go"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/cognition"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/live/bus"
	livenodes "github.com/SgtFlame/foundation/backend/features/live/nodes"
	"github.com/SgtFlame/foundation/backend/features/records/data"
)

// NodeFetch is Fetch now (forge 099-066).
const NodeFetch = "connector.fetchNow"

// fetchWait is how long the instance that runs a source has to answer.
const fetchWait = 2 * time.Second

// FetchHeld makes the event sources of the connections a record holds look
// at their services now, in place of at their next turn, and says how many
// do. Whoever may read the record may ask, though not use the connection:
// what comes reaches the app as it always does, only sooner, and nothing
// is given back. A connection with no event source (one that only sends)
// is passed over.
func FetchHeld(args features.ServiceArgs, d Deps, entity, id string) (int, error) {
	rd := data.Deps{Projections: d.Projections}
	r, _, err := data.Get(args, rd, entity, id)
	if err != nil {
		return 0, err
	}
	if r == nil {
		return 0, log.Code("record_not_found").Errorf("there is no %s %s you may read", entity, id)
	}
	types, err := data.PublishedTypes(args.Context(), rd, args.Principal.TenantID)
	if err != nil {
		return 0, err
	}
	var held []string
	for _, e := range types {
		if e.ID != entity {
			continue
		}
		for _, f := range connectionFields(e) {
			var conn string
			if json.Unmarshal(r[f], &conn) == nil && conn != "" {
				held = append(held, conn)
			}
		}
	}
	kv, err := connectors.SourcesKV(args.Context(), d.Projections.JetStream())
	if err != nil {
		return 0, err
	}
	var asked []string
	for _, conn := range held {
		if _, err := kv.Get(args.Context(), connectors.SourceKey(args.Principal.TenantID, conn)); err == nil {
			asked = append(asked, conn)
		}
	}
	ctx, cancel := context.WithTimeout(args.Context(), fetchWait)
	defer cancel()
	answers := make(chan error, len(asked))
	for _, conn := range asked {
		go func() {
			_, err := d.Dispatcher.NC.RequestWithContext(ctx, connectors.FetchSubject(args.Principal.TenantID, conn), nil)
			answers <- err
		}()
	}
	n := 0
	for range asked {
		switch err := <-answers; {
		case err == nil:
			n++
		case errors.Is(err, context.DeadlineExceeded), errors.Is(err, nats.ErrNoResponders), errors.Is(err, nats.ErrTimeout):
		default:
			return n, log.Wrap(err)
		}
	}
	return n, nil
}

func contributeFetch(reg *extensions.Registry, deps func() Deps) {
	cognition.Nodes.Register(reg, cognition.NodeType{
		Descriptor: extensions.Descriptor{ID: NodeFetch, Source: "connectors", Order: 963}, Title: "Fetch now", Category: "Connectors", External: true,
		Kinds: []string{"ui.handler", livenodes.KindAction, livenodes.KindTrigger},
		Description: "Makes the connections a record holds look for new events at once, such as a mail account's for new mail, rather than at their next turn. " +
			"The run's principal needs only to read the record; what arrives starts On connector event triggers as always. Asked again within a few seconds, it does nothing more.",
		Example:  "Fetch now for the mailAccount whose Refresh was pressed",
		Examples: cognition.ConfigExample(NodeFetch, `{"entity":"mailAccount"}`),
		Tags:     []string{"connector", "refresh", "sync", "poll", "mail"},
		Config: json.RawMessage(`{"type":"object","properties":{
			"entity":{"type":"string","title":"Entity type","description":"The type of the record that holds the connections, in its connection fields"}},"required":["entity"]}`),
		Pins: cognition.Pins{
			In: []cognition.Pin{cognition.ExecPin(cognition.Then, ""), cognition.DataPin("id", "Record", "string", "The record's id")},
			Out: []cognition.Pin{cognition.ExecPin(cognition.Then, "Fetching"), cognition.ExecPin("failed", "Not fetching"),
				cognition.DataPin("message", "Message", "string", "Why nothing is fetched")},
		},
		Sample: cognition.Values{"message": ""},
		Run: func(x *cognition.Exec, in cognition.Values) (cognition.Values, string, error) {
			var c struct{ Entity string }
			if err := x.Config(&c); err != nil {
				return nil, "", err
			}
			id, _ := cognition.Get[string](in, "id")
			if bus.DryOf(x.Context()) != nil {
				return cognition.Values{"message": ""}, cognition.Then, nil
			}
			n, err := FetchHeld(x.ServiceArgs, deps(), c.Entity, id)
			if err != nil {
				return cognition.Values{"message": err.Error()}, "failed", nil
			}
			if n == 0 {
				return cognition.Values{"message": fmt.Sprintf("nothing is listening for this %s now: its connection is off or has an error", c.Entity)}, "failed", nil
			}
			return cognition.Values{"message": ""}, cognition.Then, nil
		},
	})
}
