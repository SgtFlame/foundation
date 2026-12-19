package ssml_test

import (
	"encoding/json"
	"flag"
	"os"
	"strings"
	"testing"

	"github.com/SgtFlame/foundation/backend/features/text/ssml"
)

var update = flag.Bool("update", false, "rewrite the golden SSML")

var voice = ssml.Voice{ID: "en-US-JennyNeural", Language: "en-US", Styles: []string{"cheerful", "calm"}}

// Every mark, in testdata/narration.json, renders to testdata/narration.ssml
// (the browser's narration toolbar reads the same fixture).
func TestRenderGolden(t *testing.T) {
	raw, err := os.ReadFile("testdata/narration.json")
	if err != nil {
		t.Fatal(err)
	}
	n, err := ssml.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if ps := ssml.Check(n); len(ps) > 0 {
		t.Fatalf("the fixture: %+v", ps)
	}
	var out []string
	for _, s := range n.Segments {
		x, err := ssml.Render(s, voice, ssml.DialectAzure, []ssml.Word{{Word: "Axiom", Say: "ax-ee-um"}, {Word: "TSID", Say: "tee sid"}})
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, x)
	}
	got := strings.Join(out, "\n") + "\n"
	if *update {
		_ = os.WriteFile("testdata/narration.ssml", []byte(got), 0o644)
	}
	want, _ := os.ReadFile("testdata/narration.ssml")
	if got != string(want) {
		t.Fatalf("SSML:\n%s\nwant:\n%s", got, want)
	}
}

func TestRenderEscapesAndStyles(t *testing.T) {
	s := ssml.Segment{ID: "a", Style: "angry", Spans: []ssml.Span{{Text: `<speak> & "you"`}}}
	x, err := ssml.Render(s, voice, ssml.DialectAzure, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(x, "&lt;speak&gt; &amp; &quot;you&quot;") || strings.Contains(x, "express-as") {
		t.Fatalf("escaped, and a style the voice lacks dropped: %s", x)
	}
	s.Style = "calm"
	if x, _ = ssml.Render(s, voice, ssml.DialectAzure, nil); !strings.Contains(x, `<mstts:express-as style="calm">`) {
		t.Fatalf("a listed style: %s", x)
	}
	if x, _ = ssml.Render(s, voice, ssml.DialectPlain, nil); strings.Contains(x, "mstts") {
		t.Fatalf("plain SSML has no dialect: %s", x)
	}
	if _, err := ssml.Render(s, ssml.Voice{ID: `x"><evil`}, ssml.DialectAzure, nil); err == nil {
		t.Fatal("a voice id with markup")
	}
}

func TestCheck(t *testing.T) {
	n := ssml.Narration{Segments: []ssml.Segment{
		{ID: "a", Spans: []ssml.Span{{Text: "Hi", Emphasis: "loud"}}},
		{ID: "a", Spans: []ssml.Span{{BreakMs: 9000}}},
		{ID: "b c", Spans: []ssml.Span{{Text: "x", Rate: 400, Alias: "y", Phoneme: "z"}, {BreakMs: 200, Text: "no"}}},
	}}
	var paths []string
	for _, p := range ssml.Check(n) {
		paths = append(paths, p.Path)
	}
	want := "segments.0.spans.0.emphasis segments.1.id segments.1.spans segments.1.spans.0.breakMs segments.2.id segments.2.spans.0.rate segments.2.spans.0 segments.2.spans.1"
	if strings.Join(paths, " ") != want {
		t.Fatalf("problems at %v", paths)
	}
}

func TestSentencesAndHash(t *testing.T) {
	n := ssml.FromText("Drag this tab to the right half.  Then let go! Done")
	b, _ := json.Marshal(n)
	if len(n.Segments) != 3 || ssml.PlainText(n.Segments[1]) != "Then let go!" || n.Segments[2].ID != "s3" {
		t.Fatalf("segments: %s", b)
	}
	if ssml.Characters(ssml.Segment{Spans: []ssml.Span{{Text: "SQL", Alias: "sequel"}, {Text: " is"}}}) != 9 {
		t.Fatal("characters count an alias as said")
	}
	if ssml.Hash("<speak/>", "v", "t", "mp3") == ssml.Hash("<speak/>", "w", "t", "mp3") {
		t.Fatal("the voice changes the hash")
	}
}

// TestCheckFixtures checks the narrations of testdata/checks.json, which
// the browser's narration editor (frontend/common src/guides/narration.ts)
// checks too, so both find the same problems.
func TestCheckFixtures(t *testing.T) {
	raw, err := os.ReadFile("testdata/checks.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name      string
		Narration ssml.Narration
		Problems  []string
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		got := []string{}
		for _, p := range ssml.Check(c.Narration) {
			got = append(got, p.Path)
		}
		if strings.Join(got, " ") != strings.Join(c.Problems, " ") {
			t.Errorf("%s: problems at %v, want %v", c.Name, got, c.Problems)
		}
	}
}
