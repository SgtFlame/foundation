package infracli

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

// fakeSection keeps one section's value.
type fakeSection struct {
	fakeSender
	section string
}

func (f *fakeSection) Post(_ context.Context, path string, body any) ([]byte, error) {
	b, _ := json.Marshal(body)
	var in struct {
		Section, Scope string
		Patch          map[string]any
		Revision       int64
	}
	_ = json.Unmarshal(b, &in)
	if in.Section != f.section || in.Scope != "app" || path == "/config/set" && in.Revision != f.revision {
		return nil, errors.New("refused")
	}
	for k, v := range in.Patch {
		f.value[k] = v
	}
	if path == "/config/set" {
		f.revision++
	}
	return json.Marshal(map[string]any{"value": f.value, "revision": f.revision})
}

// The mail server is set once, the section's other settings stay, and what
// is no name or no public address is refused.
func TestSetMailServer(t *testing.T) {
	ctx := context.Background()
	f := &fakeSection{fakeSender{value: map[string]any{"host": "", "hourly": 100}, revision: 2}, "mail.service"}
	for i, changes := range []bool{true, false} {
		changed, err := SetMailServer(ctx, f, "mail.example.com", "20.1.2.3")
		if err != nil || changed != changes {
			t.Fatalf("run %d: changed %v, %v", i+1, changed, err)
		}
	}
	if f.value["host"] != "mail.example.com" || f.value["address"] != "20.1.2.3" || f.value["hourly"] != 100 {
		t.Fatalf("%v", f.value)
	}
	for _, bad := range [][2]string{{"mail", "20.1.2.3"}, {"https://mail.example.com", "20.1.2.3"}, {"mail.example.com", "10.10.0.14"}, {"mail.example.com", "::1"}, {"mail.example.com", ""}} {
		if _, err := SetMailServer(ctx, f, bad[0], bad[1]); err == nil {
			t.Errorf("%v was taken", bad)
		}
	}
}
