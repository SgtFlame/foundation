package ui

import (
	"context"
	"encoding/json"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/extensions"
)

type frames struct{ got []any }

func (f *frames) send(frame any) { f.got = append(f.got, frame) }

func (f *frames) last() PatchFrame {
	for i := len(f.got) - 1; i >= 0; i-- {
		if p, ok := f.got[i].(PatchFrame); ok {
			return p
		}
	}
	return PatchFrame{}
}

func testPage(renders map[string]int) Page {
	return Page{
		Descriptor: extensions.Descriptor{ID: "t/main"}, App: "t",
		OnOpen: func(h *Handle) error { h.Set("tab", "a"); h.Set("name", "x"); return nil },
		Render: func(r *Render) *Node {
			renders["root"]++
			return N("box", "root",
				r.Region("tabs", func(r *Render) *Node {
					renders["tabs"]++
					return N("text", "tabs").P("text", "tab "+r.State("tab").(string))
				}),
				N("text", "name").B("text", "state.name"),
			)
		},
		Handlers: map[string]func(h *Handle) error{
			"tab":  func(h *Handle) error { h.Set("tab", h.String("tab")); return nil },
			"name": func(h *Handle) error { h.Set("name", h.String("name")); return nil },
		},
	}
}

func TestRegionsAndBindingsPatchOnlyWhatChanged(t *testing.T) {
	renders := map[string]int{}
	f := &frames{}
	args := features.ServiceArgs{Ctx: context.Background(), Principal: features.LocalPrincipal()}
	s, fail := Open(args, "s1", testPage(renders), json.RawMessage(`{}`), nil, Options{Send: f.send})
	if fail != nil {
		t.Fatal(fail)
	}
	tree := f.got[0].(TreeFrame).Tree
	if tree.At([]string{"name"}).Props["text"] != "x" {
		t.Fatalf("bound prop not resolved: %+v", tree.At([]string{"name"}))
	}

	s.Event(args, "name", []string{"name"}, map[string]any{"name": "y"})
	p := f.last()
	if len(p.Patches) != 1 || p.Patches[0].Op != "props" || p.Patches[0].Props["text"] != "y" || renders["tabs"] != 1 || renders["root"] != 1 {
		t.Fatalf("a bound prop should patch alone, without rendering: %+v %v", p.Patches, renders)
	}

	s.Event(args, "tab", []string{"tabs"}, map[string]any{"tab": "b"})
	p = f.last()
	if renders["tabs"] != 2 || renders["root"] != 1 {
		t.Fatalf("only the region should render again: %v", renders)
	}
	if len(p.Patches) != 1 || p.Patches[0].Op != "props" || p.Patches[0].Props["text"] != "tab b" {
		t.Fatalf("got %+v", p.Patches)
	}

	// An event for a node the server no longer has gets the tree back
	s.Event(args, "tab", []string{"gone"}, nil)
	if tf, ok := f.got[len(f.got)-1].(TreeFrame); !ok || !tf.Stale {
		t.Fatalf("want a stale tree, got %+v", f.got[len(f.got)-1])
	}
}

func TestDiffByKey(t *testing.T) {
	old := N("box", "r", N("a", "1"), N("a", "2"), N("a", "3"))
	next := N("box", "r", N("a", "3"), N("a", "1").P("x", 1), N("a", "4"))
	patches := Diff(nil, old, next)
	// Apply them the way the browser does and compare
	got := old.Clone()
	for _, p := range patches {
		got = ApplyPatch(got, p)
	}
	if !equalJSON(got, next) {
		a, _ := json.Marshal(got)
		b, _ := json.Marshal(next)
		t.Fatalf("patches %+v gave %s, want %s", patches, a, b)
	}
}

// Siblings sharing a key (forge 18a: once ran past the list and panicked)
// replace their parent whole, as old or new
func TestDiffDuplicateKeys(t *testing.T) {
	cases := [][2]*Node{
		{N("box", "r", N("a", "1"), N("a", "2")), N("box", "r", N("a", "1"), N("a", "1"), N("a", "2"))},
		{N("box", "r", N("a", "1"), N("a", "1"), N("a", "2")), N("box", "r", N("a", "2"), N("a", "1"))},
	}
	for i, c := range cases {
		patches := Diff([]string{"p"}, c[0], c[1])
		if len(patches) != 1 || patches[0].Op != "replace" || patches[0].Node != c[1] {
			t.Errorf("case %d: %+v", i, patches)
		}
	}
}

// A patch at the root has the empty path, which travels as [], never null
func TestRootPatchesHaveAnEmptyPath(t *testing.T) {
	old := N("mui.stack", "root", N("mui.text", "a"))
	next := N("mui.stack", "root", N("mui.text", "a"), N("mui.text", "b"))
	raw, _ := json.Marshal(Diff(nil, old, next))
	if !strings.Contains(string(raw), `"path":[]`) || strings.Contains(string(raw), `"path":null`) {
		t.Fatalf("root patches: %s", raw)
	}
}

// A move or insert to the first place says so: index 0 is sent
func TestPatchesToTheFirstPlaceSendTheIndex(t *testing.T) {
	old := N("mui.stack", "root", N("mui.text", "a"), N("mui.text", "b"))
	next := N("mui.stack", "root", N("mui.text", "c"), N("mui.text", "b"), N("mui.text", "a"))
	raw, _ := json.Marshal(Diff(nil, old, next))
	if !strings.Contains(string(raw), `"op":"insert","path":[],"node":{"type":"mui.text","key":"c"},"index":0`) || !strings.Contains(string(raw), `"op":"move","path":[],"index":1,"key":"b"`) {
		t.Fatalf("patches: %s", raw)
	}
}

// An event from a node in a primitive's slot (a dialog's actions) reaches
// its handler: the slot's nodes are found by key path as children are
// (forge 45f: the Forms Share dialog's Done).
func TestEventsFromSlots(t *testing.T) {
	f := &frames{}
	args := features.ServiceArgs{Ctx: context.Background(), Principal: features.LocalPrincipal()}
	page := Page{
		Descriptor: extensions.Descriptor{ID: "t/main"}, App: "t",
		OnOpen: func(h *Handle) error { h.Set("open", true); return nil },
		Render: func(r *Render) *Node {
			d := N("mui.dialog", "dialog").B("open", "state.open")
			d.Slots = map[string][]*Node{"actions": {N("mui.button", "done").E("click", "close")}}
			return N("box", "root", d)
		},
		Handlers: map[string]func(h *Handle) error{"close": func(h *Handle) error { h.Set("open", false); return nil }},
	}
	s, fail := Open(args, "s1", page, json.RawMessage(`{}`), nil, Options{Send: f.send})
	if fail != nil {
		t.Fatal(fail)
	}
	if n := f.got[0].(TreeFrame).Tree.At([]string{"dialog", "done"}); n == nil || n.Type != "mui.button" {
		t.Fatalf("the slot's button by key path: %+v", n)
	}
	s.Event(args, "close", []string{"dialog", "done"}, nil)
	p := f.last()
	if len(p.Patches) != 1 || p.Patches[0].Props["open"] != false {
		t.Fatalf("the click should close the dialog: %+v / %+v", p.Patches, f.got[len(f.got)-1])
	}
}

// A page others keep changing rests between draws, drawing all that changed
// at once; what the person does on it is sent at once, with what waited.
func TestABusyPageDrawsChangesTogether(t *testing.T) {
	f := &frames{}
	args := features.ServiceArgs{Ctx: context.Background(), Principal: features.LocalPrincipal()}
	s, fail := Open(args, "s1", testPage(map[string]int{}), json.RawMessage(`{}`), nil, Options{Send: f.send})
	if fail != nil {
		t.Fatal(fail)
	}
	defer s.Close(true)
	change := func(name string) {
		s.state["name"] = name
		s.changed = append(s.changed, "state.name")
		s.draw()
	}
	sent := func() int { s.mu.Lock(); defer s.mu.Unlock(); return len(f.got) }

	s.mu.Lock()
	s.cost, s.drawn = 50*time.Millisecond, time.Now() // a page that takes long to draw
	for _, name := range []string{"a", "b", "c"} {
		change(name)
	}
	if len(f.got) != 1 {
		t.Fatalf("a page just drawn was drawn again at once: %+v", f.got[1:])
	}
	s.mu.Unlock()
	for start := time.Now(); sent() < 2; time.Sleep(5 * time.Millisecond) {
		if time.Since(start) > 5*time.Second {
			t.Fatal("what changed was never drawn")
		}
	}
	time.Sleep(50 * time.Millisecond)
	if p := f.last(); sent() != 2 || len(p.Patches) != 1 || p.Patches[0].Props["text"] != "c" {
		t.Fatalf("three changes should be one patch: %+v", f.got[1:])
	}

	// An event does not wait, and takes along what does
	s.mu.Lock()
	s.cost, s.drawn = time.Minute, time.Now()
	change("d")
	s.mu.Unlock()
	s.Event(args, "tab", []string{"tabs"}, map[string]any{"tab": "z"})
	if p := f.last(); len(p.Patches) != 2 {
		t.Fatalf("the event's patch should hold both: %+v", p.Patches)
	}
}

func TestNormalizeIsWhatJSONReadsBack(t *testing.T) {
	type row struct {
		A int `json:"a"`
	}
	for _, v := range []any{
		nil, "x", true, 1.5, 3, []any{1, "a", nil}, []any(nil), map[string]any(nil),
		map[string]any{"a": []any{map[string]any{"b": 2}}, "c": json.RawMessage(`{"d":[1]}`)},
		map[string]any{"row": row{A: 1}, "ids": []string{"a"}, "big": uint64(math.MaxUint32)}, math.NaN(),
	} {
		var want any
		if raw, err := json.Marshal(v); err == nil {
			_ = json.Unmarshal(raw, &want)
		}
		if got := normalize(v); !reflect.DeepEqual(got, want) {
			t.Errorf("normalize(%#v) = %#v, not %#v", v, got, want)
		}
	}
	in := map[string]any{"list": []any{"a"}}
	normalize(in).(map[string]any)["list"].([]any)[0] = "b"
	if in["list"].([]any)[0] != "a" {
		t.Error("what normalize gives is shared with what it was given")
	}
}
