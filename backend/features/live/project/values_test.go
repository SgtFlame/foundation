package project

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/nats-io/nats.go/jetstream"

	"github.com/SgtFlame/foundation/backend/features/live"
	"github.com/SgtFlame/foundation/backend/features/live/natsd"
)

type big struct {
	N    int
	Text string
}

// A large value is decoded once for all its readers, never given once it
// has changed, and the ones read longest ago make room.
func TestLargeValuesAreKept(t *testing.T) {
	ctx := context.Background()
	kv, err := natsd.StartTest(t).JS().CreateKeyValue(ctx, jetstream.KeyValueConfig{Bucket: "values"})
	if err != nil {
		t.Fatal(err)
	}
	put := func(key string, n, size int) {
		t.Helper()
		value, _ := json.Marshal(big{N: n, Text: strings.Repeat("x", size)})
		raw, _ := json.Marshal(live.Projected{Stream: "S", Seq: uint64(n), Value: value})
		if _, err := kv.Put(ctx, key, raw); err != nil {
			t.Fatal(err)
		}
	}
	var s values
	read := func(key string) (live.Projected, *big) {
		t.Helper()
		v, _, ok, err := s.get(ctx, kv, key)
		if err != nil || !ok {
			t.Fatalf("%s: %v, %v", key, ok, err)
		}
		b, err := live.Decode[*big](v)
		if err != nil {
			t.Fatal(err)
		}
		return v, b
	}

	put("app", 1, 5000)
	v, first := read("app")
	var wait sync.WaitGroup
	for range 8 {
		wait.Go(func() {
			if _, again := read("app"); again != first {
				t.Error("decoded again")
			}
		})
	}
	wait.Wait()
	put("app", 2, 5000)
	if now, b := read("app"); b.N != 2 || now.Seq != 2 || first.N != 1 {
		t.Errorf("after a change: %d at %d", b.N, now.Seq)
	}
	// A copy given another value decodes that one
	v.Value = json.RawMessage(`{"N":7}`)
	if b, err := live.Decode[*big](v); err != nil || b.N != 7 {
		t.Errorf("another value: %+v, %v", b, err)
	}

	put("small", 3, 10)
	if _, a := read("small"); a.N != 3 || len(s.by) != 1 {
		t.Errorf("small ones are not kept: %d", len(s.by))
	}
	if err := kv.Delete(ctx, "app"); err != nil {
		t.Fatal(err)
	}
	if _, _, ok, err := s.get(ctx, kv, "app"); ok || err != nil {
		t.Errorf("deleted: %v, %v", ok, err)
	}

	for i := range 40 {
		key := fmt.Sprintf("k%d", i)
		put(key, i, 900<<10)
		read(key)
	}
	if s.size > keepValues || len(s.by) != s.recent.Len() || s.by["values/k39"] == nil || s.by["values/k0"] != nil {
		t.Errorf("%d bytes in %d values", s.size, len(s.by))
	}
	s.close()
	if _, v := read("k39"); v.N != 39 || len(s.by) != 0 {
		t.Errorf("closed, it reads but keeps nothing: %+v, %d", v, len(s.by))
	}
}
