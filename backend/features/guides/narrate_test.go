package guides_test

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/guides"
	"github.com/SgtFlame/foundation/backend/features/live/bus"
	"github.com/SgtFlame/foundation/backend/features/records"
	"github.com/SgtFlame/foundation/backend/features/speech"
	"github.com/SgtFlame/foundation/backend/features/text/ssml"
)

func TestClipKey(t *testing.T) {
	a := ssml.Segment{ID: "s1", Spans: []ssml.Span{{Text: "Drag this tab."}}}
	b := a
	b.ID = "s9"
	if guides.ClipKey(a, "v") != guides.ClipKey(b, "v") {
		t.Fatal("a moved segment keeps its key")
	}
	c := ssml.Segment{ID: "s1", Spans: []ssml.Span{{Text: "Drag this tab.", Emphasis: "strong"}}}
	if guides.ClipKey(a, "v") == guides.ClipKey(c, "v") || guides.ClipKey(a, "v") == guides.ClipKey(a, "w") {
		t.Fatal("marks and the voice change the key")
	}
}

// narrator speaks through a stub provider and keeps clips with the bus,
// counting calls by ledger key as the real ledger would answer them.
type narrator struct {
	last   uint64
	st     *stack
	spoken map[string]int
	n      int
}

func newNarrator(st *stack) *narrator {
	nr := &narrator{st: st, spoken: map[string]int{}}
	st.deps.Speak = func(args features.ServiceArgs, a speech.SynthesizeArgs) (speech.Synthesized, *connectors.Error) {
		nr.spoken[a.Key]++
		nr.n++
		return speech.Synthesized{File: records.FileRef{ID: fmt.Sprintf("f%d", nr.n), Name: a.Name + ".mp3", ContentType: "audio/mpeg"}, DurationMs: 100 * ssml.Characters(a.Segment), Voice: a.Voice, Provider: "speechtest.voice"}, nil
	}
	st.deps.Send = func(args features.ServiceArgs, command, target string, a any) error {
		st.n++
		raw, _ := json.Marshal(a)
		res := st.bus.Execute(bus.Request{ServiceArgs: args, ID: fmt.Sprintf("c%d", st.n), Type: command, Target: target, Args: raw})
		if res.Common.Code >= 300 {
			return fmt.Errorf("%s: %s %+v", command, res.Common.Message, res.Problems)
		}
		nr.last = res.Seq
		return nil
	}
	return nr
}

// run runs every job the guide needs now, as the narrate jobs would.
func (nr *narrator) run(id string, seq uint64) (guides.Guide, int) {
	nr.st.t.Helper()
	g := nr.st.guide(1, id, seq)
	ns := guides.Narrations(g, nil, "")
	for _, n := range ns {
		args := features.ServiceArgs{Ctx: nr.st.t.Context(), Principal: features.Principal{Kind: features.PrincipalUser, UserID: 1, TenantID: 1}}
		if status, _, err := guides.RunNarrate(args, *nr.st.deps, n); err != nil || status != "spoken" {
			nr.st.t.Fatalf("narrate %+v: %s %v", n, status, err)
		}
	}
	if len(ns) > 0 {
		g = nr.st.guide(1, id, nr.last)
	}
	return g, len(ns)
}

func TestNarrationClips(t *testing.T) {
	st := newStack(t)
	nr := newNarrator(st)
	id := st.ok("guide.create", "", m{"title": "Dock a tab"}).Target
	st.ok("guide.addStep", id, m{"step": m{"id": "d", "do": "read", "say": "Drag it"}})
	res := st.ok("guide.setNarration", id, m{"step": "d", "text": "Drag this tab to the right half. Then let go."})
	// no voice yet: nothing to speak
	if g, n := nr.run(id, res.Seq); n != 0 || len(g.Steps[0].Clips) != 0 {
		t.Fatalf("spoke %d without a voice", n)
	}
	res = st.ok("guide.setInfo", id, m{"voice": "test-ada"})
	g, n := nr.run(id, res.Seq)
	if n != 2 || len(g.Steps[0].Clips) != 2 {
		t.Fatalf("spoke %d, clips %+v", n, g.Steps[0].Clips)
	}
	for _, seg := range g.Steps[0].Narration.Segments {
		if _, ok := guides.Current(g.Steps[0], seg.ID, g.Voice); !ok {
			t.Fatalf("segment %s has no current clip", seg.ID)
		}
	}
	// Nothing new to speak; asking again speaks nothing
	if again := guides.Narrations(g, nil, ""); len(again) != 0 {
		t.Fatalf("still to speak %+v", again)
	}
	// One sentence changed: one segment spoken
	res = st.ok("guide.setNarration", id, m{"step": "d", "text": "Drag this tab to the right half. Then let it go."})
	g, n = nr.run(id, res.Seq)
	if n != 1 || len(g.Steps[0].Clips) != 2 || nr.n != 3 {
		t.Fatalf("spoke %d (calls %d), clips %d", n, nr.n, len(g.Steps[0].Clips))
	}
	// Text split again keeps an unchanged sentence's audio under its new id
	res = st.ok("guide.setNarration", id, m{"step": "d", "narration": m{"segments": []m{{"id": "x1", "spans": []m{{"text": "Drag this tab to the right half."}}}, {"id": "x2", "spans": []m{{"text": "Then let it go."}}}}}})
	g, n = nr.run(id, res.Seq)
	if n != 0 || len(g.Steps[0].Clips) != 2 || g.Steps[0].Clips["x1"].File.ID == "" {
		t.Fatalf("re-split spoke %d, clips %+v", n, g.Steps[0].Clips)
	}
	res = st.ok("guide.setNarration", id, m{"step": "d", "text": "Drag this tab to the right half. Then let it go."})
	g, n = nr.run(id, res.Seq)
	if n != 0 || len(g.Steps[0].Clips) != 2 {
		t.Fatalf("split back spoke %d", n)
	}
	// A recording is kept, and never spoken over
	res = st.ok("guide.setClip", id, m{"step": "d", "segment": "s2", "clip": m{"file": m{"id": "rec1", "name": "mine.webm", "contentType": "audio/webm"}, "durationMs": 1800, "recorded": true}})
	res = st.ok("guide.setNarration", id, m{"step": "d", "text": "Drag this tab to the right half. Now let go."})
	g, n = nr.run(id, res.Seq)
	if n != 0 || !g.Steps[0].Clips["s2"].Recorded {
		t.Fatalf("a recorded segment was spoken again (%d)", n)
	}
	if c, ok := guides.Current(g.Steps[0], "s2", g.Voice); !ok || c.File.ID != "rec1" {
		t.Fatalf("the recording is not current: %+v", c)
	}
	if cs := guides.ClipStatus(g)["d"]; cs["s1"] != guides.ClipSpoken || cs["s2"] != guides.ClipRecorded {
		t.Fatalf("clip status %+v", cs)
	}
	g.Voice = "other"
	if cs := guides.ClipStatus(g)["d"]; cs["s1"] != guides.ClipStale || cs["s2"] != guides.ClipRecorded {
		t.Fatalf("clip status in another voice %+v", cs)
	}
	g.Voice = "test-ada"
	// A spoken clip for words the segment no longer says is dropped
	res = st.ok("guide.setClip", id, m{"step": "d", "segment": "s1", "clip": m{"key": "stale", "file": m{"id": "x"}, "durationMs": 1}})
	if g = st.guide(1, id, res.Seq); g.Steps[0].Clips["s1"].File.ID == "x" {
		t.Fatal("a stale clip was kept")
	}
	// Regenerate speaks every segment but the recorded one, under new keys
	before := nr.n
	g = st.guide(1, id, res.Seq)
	ns := guides.Narrations(g, []string{"d"}, "again1")
	if len(ns) != 1 || ns[0].Segment != "s1" || ns[0].JobID() == guides.Narrations(g, nil, "again2")[0].JobID() {
		t.Fatalf("regenerate %+v", ns)
	}
	if res := st.send(1, "guide.narrate", id, m{"again": true}); res.Common.Code >= 300 {
		t.Fatalf("narrate: %s %+v", res.Common.Message, res.Problems)
	}
	if nr.n != before {
		t.Fatal("guide.narrate spoke in the command")
	}
	// Publishing pins the clips
	res = st.ok("guide.updateStep", id, m{"id": "d", "until": m{"kind": "next"}})
	g = st.guide(1, id, res.Seq)
	res = st.ok("guide.publish", id, m{"rev": g.Rev})
	g = st.guide(1, id, res.Seq)
	if pc := g.Published.Content.Steps[0].Clips; len(pc) != 2 || pc["s2"].File.ID != "rec1" {
		t.Fatalf("published clips %+v", pc)
	}
	// Loaded again from its file, which holds no clips, it keeps the audio of
	// what it still says; one sentence changed is spoken alone (forge 77b-3)
	g = st.guide(1, id, res.Seq)
	file := func() m {
		steps := []guides.Step{}
		for _, s := range g.Steps {
			s.Clips = nil
			steps = append(steps, s)
		}
		return m{"content": m{"title": g.Title, "voice": g.Voice, "steps": steps}}
	}
	res = st.ok("guide.import", id, file())
	if g = st.guide(1, id, res.Seq); len(g.Steps[0].Clips) != 2 || !g.Steps[0].Clips["s2"].Recorded || len(guides.Narrations(g, nil, "")) != 0 {
		t.Fatalf("imported again: clips %+v, to speak %+v", g.Steps[0].Clips, guides.Narrations(g, nil, ""))
	}
	changed := *g.Steps[0].Narration
	changed.Segments = append([]ssml.Segment{{ID: "s1", Spans: []ssml.Span{{Text: "Pull this tab to the right half."}}}}, changed.Segments[1:]...)
	g.Steps[0].Narration = &changed
	res = st.ok("guide.import", id, file())
	g = st.guide(1, id, res.Seq)
	if ns := guides.Narrations(g, nil, ""); len(ns) != 1 || ns[0].Segment != "s1" || !g.Steps[0].Clips["s2"].Recorded {
		t.Fatalf("one sentence changed: %+v, clips %+v", ns, g.Steps[0].Clips)
	}
	nr.run(id, res.Seq)
	// A removed segment's clip goes with it
	res = st.ok("guide.setNarration", id, m{"step": "d", "text": "Drag this tab to the right half."})
	if g = st.guide(1, id, res.Seq); len(g.Steps[0].Clips) != 1 || len(g.Published.Content.Steps[0].Clips) != 2 {
		t.Fatalf("draft clips %d, published %d", len(g.Steps[0].Clips), len(g.Published.Content.Steps[0].Clips))
	}
}
