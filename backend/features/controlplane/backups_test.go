package controlplane_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/controlplane"
	"github.com/SgtFlame/foundation/backend/features/controlplane/ctl"
)

// TestBackups (forge 23d-7c): a host's report of its backups becomes a
// record each, the failures too, and the settings it uses its settings
// record, whose own fields a later report leaves alone; a backup the host
// no longer keeps loses its record, and an old failure is not kept.
func TestBackups(t *testing.T) {
	ctx := context.Background()
	s := newStack(t)
	host := s.create(controlplane.EntityHost, map[string]any{"name": "westus2-main-1", "provider": "lxd"})
	ht := ctl.Target{Kind: ctl.KindHost, ID: host}
	now := time.Now().UTC().Truncate(time.Second)
	at := func(hours int) time.Time { return now.Add(-time.Duration(hours) * time.Hour) }
	report := func(backups, failed []map[string]any, days int, next any) {
		t.Helper()
		f := map[string]any{"os": "Ubuntu", "backup": map[string]any{"backups": backups, "failed": failed, "account": "axiombackup1", "settingsAt": at(48), "nextAt": next,
			"settings": map[string]any{"every": "6h", "at": "", "zone": "", "beforeDeploy": true, "keepAllDays": days, "keepDailyDays": 14, "keepWeeklyWeeks": 8, "pauseLimitSeconds": 60, "noticeMinutes": 5}}}
		if err := s.ctl.PutFacts(ctx, ht, f); err != nil {
			t.Fatal(err)
		}
	}
	backup := func(hours int, id string) map[string]any {
		return map[string]any{"snapshot": id, "takenAt": at(hours), "reason": "schedule", "release": "0.3.9", "pauseMs": 4200, "bytes": 5 << 20, "counts": map[string]any{"streams": 40, "files": 7, "tables": 90}}
	}
	failed := []map[string]any{{"startedAt": at(3), "reason": "asked", "error": "sending the backup failed"}, {"startedAt": at(24 * 40), "reason": "schedule", "error": "long ago"}}
	report([]map[string]any{backup(12, "aaaa1111"), backup(6, "bbbb2222")}, failed, 7, now.Add(time.Hour))

	b1, b2 := controlplane.BackupRecord(host, at(12), false), controlplane.BackupRecord(host, at(6), false)
	bad, old := controlplane.BackupRecord(host, at(3), true), controlplane.BackupRecord(host, at(24*40), true)
	until(t, "the settings are kept", func() bool { return s.field(controlplane.EntityBackupSettings, host, "keepAllDays") == "7" })
	for id, want := range map[string]map[string]string{
		b1:  {"outcome": `"done"`, "snapshot": `"aaaa1111"`, "reason": `"schedule"`, "pauseMs": "4200", "release": `"0.3.9"`},
		b2:  {"outcome": `"done"`, "snapshot": `"bbbb2222"`},
		bad: {"outcome": `"failed"`, "error": `"sending the backup failed"`, "reason": `"asked"`},
		old: {"outcome": ""},
	} {
		for f, v := range want {
			if got := s.field(controlplane.EntityBackup, id, f); got != v {
				t.Errorf("%s's %s = %s, want %s", id, f, got, v)
			}
		}
	}
	for f, v := range map[string]string{"every": `"6h"`, "beforeDeploy": "true", "secondRegion": "true", "drillMonths": "3", "account": `"axiombackup1"`, "name": `"westus2-main-1"`} {
		if got := s.field(controlplane.EntityBackupSettings, host, f); got != v {
			t.Errorf("the settings' %s = %s, want %s", f, got, v)
		}
	}
	until(t, "the host's own facts leave the backups out", func() bool {
		f := s.field(controlplane.EntityHost, host, "facts")
		return strings.Contains(f, "Ubuntu") && !strings.Contains(f, "backup")
	})
	next := s.field(controlplane.EntityBackupSettings, host, "nextAt")
	if next == "" {
		t.Error("no next backup")
	}

	// A person's change stays; the host's word goes to applied. The next
	// time is unknown while a backup runs, and the last one stays
	s.set(controlplane.EntityBackupSettings, host, map[string]any{"keepAllDays": 3, "drillMonths": 6})
	report([]map[string]any{backup(6, "bbbb2222"), backup(0, "cccc3333")}, failed[:1], 5, nil)
	until(t, "the host's settings are reported", func() bool {
		var a map[string]any
		_ = json.Unmarshal([]byte(s.field(controlplane.EntityBackupSettings, host, "applied")), &a)
		return a["keepAllDays"] == float64(5)
	})
	if got := s.field(controlplane.EntityBackupSettings, host, "keepAllDays"); got != "3" {
		t.Errorf("a report changed the settings: %s", got)
	}
	if got := s.field(controlplane.EntityBackupSettings, host, "nextAt"); got != next {
		t.Errorf("next = %s, want %s", got, next)
	}
	if got := s.field(controlplane.EntityBackup, b1, "outcome"); got != "" {
		t.Errorf("a backup that is gone still has a record: %s", got)
	}
	if got := s.field(controlplane.EntityBackup, controlplane.BackupRecord(host, at(0), false), "snapshot"); got != `"cccc3333"` {
		t.Errorf("the new backup's snapshot = %s", got)
	}
}
