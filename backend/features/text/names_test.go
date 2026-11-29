package text

import "testing"

func TestSimilarNames(t *testing.T) {
	got := SimilarNames([]string{"Wenlan", "Wenlen", "Sela", "Kael", "Kaelen", "Brannoch", "Brannach", "Iriel", "Morwen", "Éowyn", "Eowyn", "Sela"})
	want := map[string]string{"Wenlan|Wenlen": "one letter apart", "Kael|Kaelen": "one begins the other", "Brannoch|Brannach": "one letter apart"}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for _, p := range got {
		if want[p.A+"|"+p.B] != p.Why {
			t.Fatalf("unexpected %v in %v", p, got)
		}
	}
	if len(SimilarNames([]string{"Sela", "Iriel", "Morwen", "Tobin"})) != 0 {
		t.Fatal("distinct names paired")
	}
}
