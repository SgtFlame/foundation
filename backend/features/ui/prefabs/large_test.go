package prefabs_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/live/bus"
	"github.com/SgtFlame/foundation/backend/features/records/data"
	"github.com/SgtFlame/foundation/backend/features/records/entities"
	"github.com/SgtFlame/foundation/backend/features/ui"
)

// The 50 000 message check (forge 26d-4's acceptance): a reverse list over
// a channel of 50 000 messages, sorted by an index as Messaging's is, opens
// at the latest without reading the rest. Slow to seed, so it runs only
// with FOUNDATION_LARGE=1.
func TestAReverseListOpensFiftyThousandAtTheLatest(t *testing.T) {
	if os.Getenv("FOUNDATION_LARGE") == "" {
		t.Skip("set FOUNDATION_LARGE=1 to seed 50 000 records")
	}
	const n = 50000
	st := newRender(t)
	st.do("entity.create", "msg", map[string]any{"name": "Msg", "fields": []map[string]any{
		{"name": "channel", "type": "text"}, {"name": "at", "type": "number"}, {"name": "text", "type": "text"}}})
	st.do("entity.addIndex", "msg", map[string]any{"fields": []string{"channel", "at"}})
	st.do("entity.publish", "msg", map[string]int{"rev": st.rev(entities.DraftProjector, "entity.msg", "msg")})
	if _, err := st.p.WaitFor(context.Background(), 1, entities.PublishedProjector, "entity.msg", st.seq["msg"], 2*time.Second); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	var wg sync.WaitGroup
	work := make(chan int)
	for range 16 {
		wg.Go(func() {
			for i := range work {
				raw, _ := json.Marshal(map[string]any{"entity": "msg", "values": map[string]any{"channel": "design", "at": i, "text": fmt.Sprintf("Message %05d", i)}})
				if res := st.bus.Execute(bus.Request{ServiceArgs: user(), ID: fmt.Sprintf("big%d", i), Type: "record.create", Args: raw}); res.Common.Code >= 300 {
					t.Errorf("record %d: %s", i, res.Common.Message)
				}
			}
		})
	}
	for i := range n {
		work <- i
	}
	close(work)
	wg.Wait()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	if err := st.p.Settle(ctx, 1, data.Projector); err != nil {
		t.Fatal(err)
	}
	t.Logf("seeded and projected %d records in %s", n, time.Since(start).Round(time.Second))

	st.do("prefab.create", "bigChannel", map[string]any{"name": "Big channel"})
	st.insert("bigChannel", "", map[string]any{"type": "mui.virtualList", "key": "list", "props": map[string]any{
		"entity": "msg", "where": map[string]any{"channel": "design"}, "sort": []map[string]any{{"field": "at", "desc": true}},
		"as": "m", "reverse": true, "pageSize": 50}})
	st.insert("bigChannel", "list", map[string]any{"type": "mui.text", "key": "text", "bind": map[string]any{"text": "m.text"}})
	st.publish("bigChannel")
	p := ui.PrefabPage("bigChannel", "", nil)
	p.ID, p.App, p.Title = "test/big", "test", "Big"
	// Each read on its own first, to see where time goes
	dd := data.Deps{Projections: st.p, Bus: st.bus}
	at := time.Now()
	res, err := data.Find(user(), dd, data.Query{Entity: "msg", Where: map[string]json.RawMessage{"channel": json.RawMessage(`"design"`)}, Sort: []data.Sort{{Field: "at", Desc: true}}, Limit: 50})
	t.Logf("find in %s: %d records, plan %+v, err %v", time.Since(at).Round(time.Millisecond), len(res.Records), res.Plan, err)
	at = time.Now()
	sum, err := data.Summarize(user(), dd, data.Aggregation{Entity: "msg", Where: map[string]json.RawMessage{"channel": json.RawMessage(`"design"`)}, Aggregates: []data.Aggregate{{Op: "count"}}})
	t.Logf("count in %s: %+v %v", time.Since(at).Round(time.Millisecond), sum, err)
	opened := time.Now()
	ss := st.open(p)
	tree := ss.follow(ss.tree(), "the latest messages", func(n *ui.Node) bool {
		return len(n.Children) > 0 && n.Children[0].Props["text"] == fmt.Sprintf("Message %05d", 49999)
	})
	took := time.Since(opened)
	t.Logf("opened at the latest in %s: count %v, %d rows", took.Round(time.Millisecond), tree.Props["count"], len(tree.Children))
	if took > 3*time.Second {
		t.Errorf("opening took %s", took)
	}
	if num(tree.Props["offset"]) != 0 || len(tree.Children) > 200 {
		t.Errorf("the window: %s", summary(tree))
	}
	// The count comes later, read without holding up the opening
	ss.follow(tree, "the count", func(n *ui.Node) bool { return num(n.Props["count"]) == 50000 })
}
