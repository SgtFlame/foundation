package infracli

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/live/liveclient"
)

// fakeSender keeps the setting, and refuses the first tests.
type fakeSender struct {
	fakeContacts
	value    map[string]any
	revision int64
	refuse   int
	tests    int
}

func (f *fakeSender) Post(_ context.Context, path string, body any) ([]byte, error) {
	b, _ := json.Marshal(body)
	var in struct {
		Section, Scope string
		Patch          map[string]any
		Revision       int64
	}
	_ = json.Unmarshal(b, &in)
	if in.Section != "identity.mail" || in.Scope != "app" {
		return nil, &liveclient.StatusError{}
	}
	if path == "/config/set" {
		if in.Revision != f.revision {
			return nil, &liveclient.StatusError{}
		}
		for k, v := range in.Patch {
			f.value[k] = v
		}
		f.revision++
	}
	return json.Marshal(map[string]any{"value": f.value, "revision": f.revision})
}

func (f *fakeSender) Call(context.Context, string, json.RawMessage) ([]liveclient.Event, error) {
	if f.tests++; f.tests <= f.refuse {
		return []liveclient.Event{{Event: "result", Data: json.RawMessage(`{"ok":false,"error":"the server refused the password"}`)}}, nil
	}
	return []liveclient.Event{{Event: "result", Data: json.RawMessage(`{"ok":true}`)}}, nil
}

// The setting is changed once, and what is not named stays.
func TestSetMailSender(t *testing.T) {
	ctx := context.Background()
	f := &fakeSender{value: map[string]any{"connection": "", "from": "", "replyTo": "me@example.com"}, revision: 4}
	want := MailSender{Connection: "c1", From: "no-reply@example.com"}
	for i, changes := range []bool{true, false} {
		changed, err := SetMailSender(ctx, f, want)
		if err != nil || changed != changes {
			t.Fatalf("run %d: changed %v, %v", i+1, changed, err)
		}
	}
	if f.revision != 5 || f.value["connection"] != "c1" || f.value["from"] != "no-reply@example.com" || f.value["replyTo"] != "me@example.com" {
		t.Errorf("%d %v", f.revision, f.value)
	}
	if _, err := SetMailSender(ctx, f, MailSender{ReplyTo: "Me <me@example.org>"}); err == nil || f.revision != 5 {
		t.Errorf("what is no address: %v", err)
	}
}

// A new password that does not work yet is tried again, but not for ever.
func TestTestMailSender(t *testing.T) {
	var out strings.Builder
	f := &fakeSender{refuse: 2}
	if err := TestMailSender(context.Background(), f, "me@example.com", time.Minute, time.Millisecond, &out); err != nil || f.tests != 3 {
		t.Fatalf("%d tests: %v", f.tests, err)
	}
	f = &fakeSender{refuse: 1000}
	if err := TestMailSender(context.Background(), f, "me@example.com", 0, time.Millisecond, &out); err == nil || !strings.Contains(err.Error(), "refused the password") || f.tests != 1 {
		t.Errorf("%d tests: %v", f.tests, err)
	}
}
