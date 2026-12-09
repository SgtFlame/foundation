package prefabs_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/records/entities"
	"github.com/SgtFlame/foundation/backend/features/ui"
)

// Forge 47a-2: a mui.timeline given an entity holds a window of its
// records, sorted by lane then start, and sends each lane's count and the
// span of every record, so the browser lays out all rows with few loaded.
func TestATimelineWindowsItsRecords(t *testing.T) {
	st := newRender(t)
	st.do("entity.create", "job", map[string]any{"name": "Job", "fields": []map[string]any{
		{"name": "title", "type": "text"}, {"name": "lane", "type": "text"}, {"name": "start", "type": "date"}, {"name": "due", "type": "date"}}})
	st.do("entity.publish", "job", map[string]int{"rev": st.rev(entities.DraftProjector, "entity.job", "job")})
	if _, err := st.p.WaitFor(context.Background(), 1, entities.PublishedProjector, "entity.job", st.seq["job"], 2*time.Second); err != nil {
		t.Fatal(err)
	}
	day := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := range 90 {
		lane := []string{"build", "design", "launch"}[i%3]
		s := day.AddDate(0, 0, i)
		st.do("record.create", "", map[string]any{"entity": "job", "values": map[string]any{"title": fmt.Sprintf("Job %02d", i), "lane": lane,
			"start": s.Format("2006-01-02"), "due": s.AddDate(0, 0, 3).Format("2006-01-02")}})
	}
	st.do("prefab.create", "jobTimeline", map[string]any{"name": "Job timeline"})
	st.insert("jobTimeline", "", map[string]any{"type": "mui.timeline", "key": "timeline", "props": map[string]any{"entity": "job", "pageSize": 10,
		"startField": "start", "endField": "due", "groupField": "lane", "labelField": "title"}})
	st.publish("jobTimeline")
	p := ui.PrefabPage("jobTimeline", "", nil)
	p.ID, p.App, p.Title = "test/timeline", "test", "Timeline"
	ss := st.open(p)
	tree := ss.follow(ss.tree(), "the first window and its lanes", func(n *ui.Node) bool {
		rows, _ := n.Props["rows"].([]any)
		lanes, _ := n.Props["lanes"].([]any)
		return num(n.Props["count"]) == 90 && len(rows) == 20 && len(lanes) == 3
	})
	rows := tree.Props["rows"].([]any)
	first, _ := rows[0].(map[string]any)
	lanes := tree.Props["lanes"].([]any)
	if first["lane"] != "build" || first["title"] != "Job 00" || fmt.Sprint(lanes[0]) != "map[count:30 key:build]" || fmt.Sprint(lanes[2]) != "map[count:30 key:launch]" {
		t.Errorf("sorted by lane then start: first %v, lanes %v", first, lanes)
	}
	if tree.Props["spanFrom"] != "2027-01-01" || tree.Props["spanTo"] != "2027-04-03" {
		t.Errorf("the span: %v to %v", tree.Props["spanFrom"], tree.Props["spanTo"])
	}
	if _, ok := tree.Props["entity"]; ok {
		t.Errorf("entity is the server's")
	}
	// the design lane's rows, far down
	handler := tree.On["window"].Handler
	ss.s.Event(user(), handler, []string{}, map[string]any{"first": 40.0, "last": 49.0})
	tree = ss.follow(tree, "the window moved", func(n *ui.Node) bool {
		rows, _ := n.Props["rows"].([]any)
		return num(n.Props["offset"]) == 30 && len(rows) > 0
	})
	rows = tree.Props["rows"].([]any)
	if r, _ := rows[0].(map[string]any); r["lane"] != "design" || r["title"] != "Job 01" {
		t.Errorf("row 30: %v", r)
	}
}
