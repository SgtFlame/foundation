package cognitionnodes

import (
	"slices"
	"strconv"
	"testing"
)

func TestIdentifiersAreTheExpressionsInputs(t *testing.T) {
	for src, want := range map[string][]string{
		"count + 1":                           {"count"},
		`"Hello " + name`:                     {"name"},
		"source != target":                    {"source", "target"},
		"len(items) > max ? max : len(items)": {"items", "max"},
		"let x = a * 2; x + b":                {"a", "b"},
		"state.value ?? 0":                    {"state"},
	} {
		got, err := Identifiers(src)
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("Identifiers(%q) = %v, %v; want %v", src, got, err, want)
		}
	}
	v, err := Eval("(args.by ?? 1) * 2", map[string]any{"args": map[string]any{}})
	if err != nil || v != 2 {
		t.Errorf("Eval = %v, %v", v, err)
	}
	if v, err := Eval("count + 1", map[string]any{"count": 41}); err != nil || v != 42 {
		t.Errorf("an input named count = %v, %v", v, err)
	}
	if got := groupThousands("-1234567.50"); got != "-1,234,567.50" {
		t.Errorf("groupThousands = %s", got)
	}
}

// Stable bucket gives a key the same bucket every time, spread over 0 to 99.
func TestBucket(t *testing.T) {
	if Bucket("s1", "s1-c1") != Bucket("s1", "s1-c1") {
		t.Fatal("not stable")
	}
	if got := Bucket("s1", "s1-c1"); got < 0 || got > 99 {
		t.Fatalf("bucket %d", got)
	}
	b := 0
	for i := 0; i < 10000; i++ {
		if Bucket("send", "send-"+strconv.Itoa(i)) < 50 {
			b++
		}
	}
	if b < 4700 || b > 5300 {
		t.Errorf("%d of 10000 under 50", b)
	}
}
