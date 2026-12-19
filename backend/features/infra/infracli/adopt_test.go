package infracli

import (
	"context"
	"encoding/json"
	"io"
	"testing"

	"github.com/SgtFlame/foundation/backend/features/live/liveclient"
)

// fakeRecords keeps records in memory by entity and id.
type fakeRecords struct {
	recs     map[string]map[string]any
	commands []string
}

func (f *fakeRecords) Snapshot(_ context.Context, query string, params json.RawMessage) (json.RawMessage, error) {
	var p struct{ Entity, ID string }
	_ = json.Unmarshal(params, &p)
	if r, ok := f.recs[p.Entity+"/"+p.ID]; ok {
		return json.Marshal(r)
	}
	return json.RawMessage(`null`), nil
}

func (f *fakeRecords) Send(_ context.Context, cmd liveclient.Command) (liveclient.Reply, error) {
	f.commands = append(f.commands, cmd.Command+" "+cmd.Target)
	var a struct {
		Entity string
		Values map[string]any
		Set    map[string]any
	}
	_ = json.Unmarshal(cmd.Args, &a)
	key := a.Entity + "/" + cmd.Target
	if f.recs[key] == nil {
		f.recs[key] = map[string]any{}
	}
	for k, v := range a.Values {
		f.recs[key][k] = v
	}
	for k, v := range a.Set {
		f.recs[key][k] = v
	}
	return liveclient.Reply{OK: true}, nil
}

func (f *fakeRecords) Call(context.Context, string, json.RawMessage) ([]liveclient.Event, error) {
	return nil, nil
}

func TestAdoptTwice(t *testing.T) {
	f := &fakeRecords{recs: map[string]map[string]any{}}
	spec := AdoptSpec{Site: "westus2", Pool: "main", Index: 1, Provider: "azure", Address: "10.10.0.1", Instances: []string{"vault", "nats"}}
	res, err := Adopt(context.Background(), f, spec, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if res.Host != "host.host_westus2_main_1" || res.Instances["vault"] != "inst.instance_westus2_vault_vault_1" {
		t.Fatalf("targets: %+v", res)
	}
	if len(f.commands) != 3 {
		t.Fatalf("first run sent %v", f.commands)
	}
	if got := f.recs["infraInstance/instance_westus2_nats_nats_1"]["host"]; got != "host_westus2_main_1" {
		t.Fatalf("instance's host: %v", got)
	}
	f.commands = nil
	if res, err = Adopt(context.Background(), f, spec, io.Discard); err != nil || len(f.commands) != 0 || len(res.Changed) != 0 {
		t.Fatalf("second run: %v %v %v", err, f.commands, res.Changed)
	}
	spec.Address = "10.10.0.2"
	if _, err = Adopt(context.Background(), f, spec, io.Discard); err != nil || len(f.commands) != 1 || f.commands[0] != "record.update host_westus2_main_1" {
		t.Fatalf("a changed address: %v %v", err, f.commands)
	}
	spec.Instances = []string{"bad name"}
	if _, err = Adopt(context.Background(), f, spec, io.Discard); err == nil {
		t.Fatal("a bad instance name was taken")
	}
}
