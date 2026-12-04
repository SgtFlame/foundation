package dataclass

import (
	"context"
	"encoding/json"
	"testing"
)

func TestSet(t *testing.T) {
	s := Of(MNPI, Public, "nonsense", "")
	if !s.Has(MNPI) || !s.Has(Public) || s.Has(Internal) || s.Highest() != MNPI || s.String() != "public,mnpi" {
		t.Fatalf("set %v", s)
	}
	b, _ := json.Marshal(s)
	if string(b) != `["public","mnpi"]` {
		t.Fatalf("json %s", b)
	}
	var back Set
	if json.Unmarshal(b, &back) != nil || back != s {
		t.Fatalf("back %v", back)
	}
	if b, _ := json.Marshal(Set(0)); string(b) != `[]` {
		t.Fatalf("empty %s", b)
	}
}

func TestHolder(t *testing.T) {
	Note(context.Background(), MNPI) // no holder: nothing happens
	ctx := Ensure(context.Background())
	if Ensure(ctx) != ctx {
		t.Fatal("Ensure replaced the holder")
	}
	Note(ctx, "", Confidential)
	if Held(ctx) != Of(Internal, Confidential) {
		t.Fatalf("held %v", Held(ctx))
	}
}
