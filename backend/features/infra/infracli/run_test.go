package infracli

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/live/liveclient"
)

// fakeRun is a server whose run goes running, then done.
type fakeRun struct {
	created json.RawMessage
	reads   int
}

func (f *fakeRun) Snapshot(_ context.Context, query string, _ json.RawMessage) (json.RawMessage, error) {
	if query == "records.list" {
		return json.RawMessage(`[{"machine":"postgres","order":1,"phase":"done","message":"up to date"},{"machine":"vault","order":0,"phase":"done","message":"upgraded 1","needsReboot":true}]`), nil
	}
	f.reads++
	if f.reads < 2 {
		return json.RawMessage(`{"status":"running","lines":[{"target":"host.h","seq":1,"line":"starting"}]}`), nil
	}
	return json.RawMessage(`{"status":"done","lines":[{"target":"host.h","seq":1,"line":"starting"},{"target":"host.h","seq":2,"line":"finished"}]}`), nil
}

func (f *fakeRun) Send(_ context.Context, cmd liveclient.Command) (liveclient.Reply, error) {
	f.created = cmd.Args
	return liveclient.Reply{OK: true, Target: "77"}, nil
}

func (f *fakeRun) Call(context.Context, string, json.RawMessage) ([]liveclient.Event, error) {
	return nil, nil
}

func TestStartRun(t *testing.T) {
	f := &fakeRun{}
	var out strings.Builder
	res, err := StartRun(context.Background(), f, RunSpec{Script: "maintain", Targets: []string{"host.h"}, Args: json.RawMessage(`{"only":["vault"]}`), DryRun: true, Timeout: time.Hour}, time.Minute, &out)
	if err != nil || res.Status != "done" || res.Run != "77" {
		t.Fatalf("%+v %v", res, err)
	}
	var made struct {
		Values map[string]any `json:"values"`
	}
	_ = json.Unmarshal(f.created, &made)
	if made.Values["script"] != "builtin_maintain" || made.Values["dryRun"] != true || made.Values["timeoutSeconds"] != float64(3600) {
		t.Fatalf("made %s", f.created)
	}
	want := "run 77 started\n  starting\nvault: done, upgraded 1; needs a reboot\npostgres: done, up to date\n  finished\n"
	if out.String() != want {
		t.Fatalf("printed:\n%s\nwant:\n%s", out.String(), want)
	}
}
