package infracli

import (
	"context"
	"encoding/json"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/live/liveclient"
)

// fakeContacts keeps contacts, and a host that answers a test at once.
type fakeContacts struct {
	rows   map[string]map[string]any
	sent   []string
	refuse string
}

func (f *fakeContacts) Snapshot(_ context.Context, _ string, params json.RawMessage) (json.RawMessage, error) {
	var out []map[string]any
	if strings.Contains(string(params), "infraHost") {
		tests := map[string]any{}
		for id, r := range f.rows {
			if a := r["testAsked"]; a != nil {
				tests[id] = map[string]any{"asked": a, "sentAt": "2026-12-22T12:00:00Z", "error": f.refuse}
			}
		}
		out = append(out, map[string]any{"facts": map[string]any{"alerts": map[string]any{"tests": tests}}})
	} else {
		for id, r := range f.rows {
			row := maps.Clone(r)
			row["_id"] = id
			out = append(out, row)
		}
	}
	return json.Marshal(out)
}

func (f *fakeContacts) Send(_ context.Context, cmd liveclient.Command) (liveclient.Reply, error) {
	var a struct{ Values, Set map[string]any }
	_ = json.Unmarshal(cmd.Args, &a)
	if cmd.Command == "record.create" {
		f.rows[cmd.Target] = map[string]any{"enabled": true}
	}
	maps.Copy(f.rows[cmd.Target], a.Values)
	maps.Copy(f.rows[cmd.Target], a.Set)
	f.sent = append(f.sent, cmd.Command+" "+cmd.Target)
	return liveclient.Reply{OK: true, Target: cmd.Target}, nil
}

func (f *fakeContacts) Call(context.Context, string, json.RawMessage) ([]liveclient.Event, error) {
	return nil, nil
}

func TestContacts(t *testing.T) {
	ctx := context.Background()
	f := &fakeContacts{rows: map[string]map[string]any{"77": {"name": "Off", "email": "off@example.com", "order": "main", "enabled": false, "azureEmail": "off@example.com"}}}
	do := func(s ContactsSpec) (string, []ContactRow, error) {
		f.sent = nil
		var out strings.Builder
		rows, err := Contacts(ctx, f, s, time.Second, &out)
		return out.String() + strings.Join(f.sent, ","), rows, err
	}
	spec := ContactsSpec{Main: "one@example.com", Backup: "two@example.com"}
	got, rows, err := do(spec)
	if err != nil || got != "main: one@example.com\nbackup: two@example.com\nrecord.create contact_main,record.create contact_backup" {
		t.Fatalf("%s %v", got, err)
	}
	if len(rows) != 3 || rows[2].ID != contactBackup {
		t.Errorf("%+v", rows)
	}
	if got, _, err = do(spec); err != nil || got != "" {
		t.Errorf("a second time: %s %v", got, err)
	}
	if got, _, err = do(ContactsSpec{Test: true}); err != nil || strings.Count(got, "a test mail was sent") != 2 {
		t.Errorf("%s %v", got, err)
	}
	f.refuse = "no mail server"
	if got, _, err = do(ContactsSpec{Test: true}); err == nil || strings.Count(got, "not sent: no mail server") != 2 {
		t.Errorf("%s %v", got, err)
	}
	if _, _, err = do(ContactsSpec{AzureGiven: true}); err != nil || f.rows[contactMain]["azureEmail"] != "one@example.com" || f.rows["77"]["azureEmail"] != "" {
		t.Errorf("%+v %v", f.rows, err)
	}
	if _, _, err = do(ContactsSpec{Main: "One <one@example.com>"}); err == nil {
		t.Error("it took a name for an address")
	}
}
