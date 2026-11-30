package prosody

import (
	"slices"
	"strings"
	"testing"
)

// Shakespeare's Sonnet 18 (public domain).
const sonnet18 = `Shall I compare thee to a summer's day?
Thou art more lovely and more temperate:
Rough winds do shake the darling buds of May,
And summer's lease hath all too short a date;
Sometime too hot the eye of heaven shines,
And often is his gold complexion dimm'd;
And every fair from fair sometime declines,
By chance or nature's changing course untrimm'd;
But thy eternal summer shall not fade,
Nor lose possession of that fair thou ow'st;
Nor shall death brag thou wander'st in his shade,
When in eternal lines to time thou grow'st:
So long as men can breathe or eyes can see,
So long lives this, and this gives life to thee.`

// Edward Lear (public domain).
const limerick = `There was an Old Man with a beard,
Who said, "It is just as I feared!
Two Owls and a Hen,
Four Larks and a Wren,
Have all built their nests in my beard!"`

func TestWords(t *testing.T) {
	if w := WordOf("Temperate"); !w.Known || w.Syllables < 2 || w.Stress[0] != '1' {
		t.Fatalf("temperate: %+v", w)
	}
	if w := WordOf("glorbification"); w.Known || w.Syllables < 4 {
		t.Fatalf("an unknown word by rules: %+v", w)
	}
	if n := Syllables("Shall I compare thee to a summer's day?"); n != 10 {
		t.Fatalf("syllables: %d", n)
	}
	if r := Rhymes("day", 50); !slices.Contains(r, "may") || !slices.Contains(r, "way") {
		t.Fatalf("rhymes for day: %v", r)
	}
	if k := RhymeKind("day", "May"); k != "perfect" {
		t.Fatalf("day, May: %s", k)
	}
	if k := RhymeKind("love", "move"); k != "eye" {
		t.Fatalf("love, move: %s", k)
	}
	if w := WithStress("01", "day", 50); len(w) == 0 || !slices.Contains(w, "away") {
		t.Fatalf("iambs rhyming with day: %v", w)
	}
}

func TestScan(t *testing.T) {
	sc := Scan(sonnet18)
	if sc.Lines != 14 || sc.Meter != "iambic pentameter" {
		t.Fatalf("the sonnet: %d lines, %s", sc.Lines, sc.Meter)
	}
	// the sonnet's rhymes, temperate/date and shines/declines among them
	if !strings.HasPrefix(sc.Scheme, "abab") || !strings.HasSuffix(sc.Scheme, "gg") {
		t.Fatalf("scheme: %s", sc.Scheme)
	}
	if d := Check(sonnet18, mustForm(t, "shakespeareanSonnet")); len(d) > 4 {
		t.Fatalf("the sonnet departs from its form in %d places: %+v", len(d), d)
	}
	if sc := Scan(limerick); sc.Scheme != "aabba" {
		t.Fatalf("the limerick's scheme: %s", sc.Scheme)
	}
}

func TestForms(t *testing.T) {
	// a sonnet cut short and out of rhyme
	short := strings.Join(strings.Split(sonnet18, "\n")[:12], "\n")
	d := Check(short, mustForm(t, "shakespeareanSonnet"))
	if len(d) == 0 || !strings.Contains(d[0].Message, "has 14 lines; this has 12") {
		t.Fatalf("a short sonnet: %+v", d)
	}
	haiku := "an old silent pond\na frog jumps into the pond\nsplash silence again"
	if d := Check(haiku, mustForm(t, "haiku")); len(d) != 0 {
		t.Fatalf("a haiku: %+v", d)
	}
	if d := Check("an old silent pond\na frog jumps in\nsplash silence again", mustForm(t, "haiku")); len(d) != 1 || d[0].Line != 2 {
		t.Fatalf("a short middle line: %+v", d)
	}
	vil := "one line repeats here\nsecond\nthird line repeats too\n\nfour\nfive\none line repeats here"
	f := mustForm(t, "villanelle")
	found := false
	for _, x := range Check(vil, f) {
		found = found || strings.Contains(x.Message, "has 19 lines")
	}
	if !found {
		t.Fatal("a short villanelle passed")
	}
	if _, ok := FormOf("Petrarchan sonnet"); !ok {
		t.Fatal("forms by name")
	}
	if d := Check(sonnet18, mustForm(t, "freeVerse")); len(d) != 0 {
		t.Fatalf("free verse: %+v", d)
	}
}

func mustForm(t *testing.T, id string) Form {
	t.Helper()
	f, ok := FormOf(id)
	if !ok {
		t.Fatalf("no form %s", id)
	}
	return f
}
