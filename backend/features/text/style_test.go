package text

import "testing"

func TestReadability(t *testing.T) {
	r := ReadabilityOf("The cat sat on the mat. The report was written by the team. Short one.", 25)
	if r.Sentences != 3 || r.Words != 15 {
		t.Fatalf("counts: %+v", r)
	}
	if r.ReadingEase < 60 {
		t.Errorf("plain text reads hard: %v", r.ReadingEase)
	}
	passive := 0
	for _, f := range r.Findings {
		if f.Kind == "passive" {
			passive++
			if f.Quote != "was written" {
				t.Errorf("passive quote %q", f.Quote)
			}
		}
	}
	if passive != 1 {
		t.Errorf("passive findings: %+v", r.Findings)
	}
	long := ReadabilityOf("One two three four five six seven eight nine ten eleven twelve.", 10)
	if len(long.Findings) != 1 || long.Findings[0].Kind != "long" {
		t.Errorf("long: %+v", long.Findings)
	}
	hard := ReadabilityOf("Institutional considerations notwithstanding, organizational transformation necessitates comprehensive reconceptualization.", 25)
	if hard.ReadingEase >= r.ReadingEase {
		t.Errorf("hard text reads as easy: %v >= %v", hard.ReadingEase, r.ReadingEase)
	}
}

func TestRepetitions(t *testing.T) {
	s := "The dragon flew over the valley. The dragon landed. Dragons are rare. Suddenly the wind rose. Suddenly it fell."
	fs := Repetitions(s, 30)
	var kinds []string
	for _, f := range fs {
		kinds = append(kinds, f.Kind+":"+f.Quote)
		if s[f.Start:f.End] != f.Quote {
			t.Errorf("offsets of %+v", f)
		}
	}
	want := map[string]bool{"repetition:dragon": true, "repetition:Suddenly": true, "opening:Suddenly": true}
	for k := range want {
		found := false
		for _, g := range kinds {
			found = found || g == k
		}
		if !found {
			t.Errorf("missing %s in %v", k, kinds)
		}
	}
	for _, g := range kinds {
		if g == "opening:The" {
			t.Errorf("stop word opening reported: %v", kinds)
		}
	}
}

func TestGlossaryCheck(t *testing.T) {
	s := "Javascript runs in the browser. JavaScript is fine. We log in with the login page. E-mail us."
	fs := GlossaryCheck(s, []Term{{Term: "JavaScript"}, {Term: "sign in", Avoid: []string{"log in"}}, {Term: "email", Avoid: []string{"e-mail"}}})
	var got []string
	for _, f := range fs {
		got = append(got, f.Quote)
		if s[f.Start:f.End] != f.Quote {
			t.Errorf("offsets of %+v", f)
		}
	}
	if len(got) != 3 || got[0] != "Javascript" || got[1] != "log in" || got[2] != "E-mail" {
		t.Errorf("findings %v", got)
	}
	if fs := GlossaryCheck("Email us.", []Term{{Term: "email"}}); len(fs) != 0 {
		t.Errorf("a capital at a sentence's start: %+v", fs)
	}
}
