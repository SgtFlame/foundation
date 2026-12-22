package controlplane

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"github.com/SgtFlame/foundation/backend/features/controlplane/ctl"
	"github.com/SgtFlame/foundation/backend/features/live/bus"
	"github.com/SgtFlame/foundation/backend/features/records/data"
)

// Backups (forge 23d-7c): a host that takes backups of the hosted Axiom
// reports them, and the settings it takes them by, in its facts
// (daemon.BackupFacts). foldBackups keeps them as infraBackup records and
// the host's infraBackupSettings.

const (
	EntityBackup         = "infraBackup"
	EntityBackupSettings = "infraBackupSettings"
)

// KeepFailures is how long a failed backup's record is kept.
const KeepFailures = 30 * 24 * time.Hour

// BackupReport is a host's word on its backups, facts.backup: every one
// the storage holds, the tries that failed lately and the settings in use.
type BackupReport struct {
	Backups  []Backup       `json:"backups"`
	Failed   []FailedBackup `json:"failed"`
	Settings map[string]any `json:"settings"`
	// SettingsAt is when the settings last changed on the host, NextAt when
	// its timer takes the next backup.
	SettingsAt *time.Time `json:"settingsAt"`
	NextAt     *time.Time `json:"nextAt"`
	Account    string     `json:"account"`
}

// Backup is one backup the storage holds.
type Backup struct {
	Snapshot string          `json:"snapshot"`
	TakenAt  time.Time       `json:"takenAt"`
	Reason   string          `json:"reason"`
	Release  string          `json:"release"`
	PauseMs  int64           `json:"pauseMs"`
	Bytes    int64           `json:"bytes"`
	Counts   json.RawMessage `json:"counts,omitempty"`
}

// FailedBackup is a try that made none.
type FailedBackup struct {
	StartedAt time.Time `json:"startedAt"`
	Reason    string    `json:"reason"`
	Error     string    `json:"error"`
}

// backupSettings are the settings a host reports under the same names as
// the record's fields.
var backupSettings = []string{"every", "at", "zone", "beforeDeploy", "keepAllDays", "keepDailyDays", "keepWeeklyWeeks", "pauseLimitSeconds", "noticeMinutes"}

// BackupRecord is the record id of a host's backup, or failure, of a time.
func BackupRecord(host string, at time.Time, failed bool) string {
	id := host + "_" + strconv.FormatInt(at.Unix(), 10)
	if failed {
		id += "_failed"
	}
	return id
}

var backupReasons = map[string]bool{"schedule": true, "asked": true, "deploy": true}

// foldBackups brings a host's backup records in step with its report.
// Every record's id comes from the backup and every command's from what it
// does, so each process may do it.
func foldBackups(ctx context.Context, d Deps, t ctl.Target, rep BackupReport, now time.Time) error {
	args := rootArgs(ctx)
	host, _, err := data.Get(args, d.Data, EntityHost, t.ID)
	if err != nil {
		return log.Wrap(err)
	}
	if host == nil {
		return nil // a host nobody has a record of
	}
	want := map[string]map[string]any{}
	for _, b := range rep.Backups {
		v := map[string]any{"name": b.TakenAt.UTC().Format("2006-01-02 15:04 UTC"), "host": t.ID, "takenAt": b.TakenAt.UTC(), "outcome": "done",
			"release": b.Release, "pauseMs": b.PauseMs, "bytes": b.Bytes, "snapshot": b.Snapshot}
		if backupReasons[b.Reason] {
			v["reason"] = b.Reason
		}
		if len(b.Counts) > 0 && string(b.Counts) != "null" {
			v["counts"] = b.Counts
		}
		want[BackupRecord(t.ID, b.TakenAt, false)] = v
	}
	for _, f := range rep.Failed {
		if now.Sub(f.StartedAt) > KeepFailures {
			continue
		}
		v := map[string]any{"name": f.StartedAt.UTC().Format("2006-01-02 15:04 UTC"), "host": t.ID, "takenAt": f.StartedAt.UTC(), "outcome": "failed", "error": f.Error}
		if backupReasons[f.Reason] {
			v["reason"] = f.Reason
		}
		want[BackupRecord(t.ID, f.StartedAt, true)] = v
	}
	have, err := all(ctx, d, EntityBackup)
	if err != nil {
		return err
	}
	do := func(id, typ, target string, a map[string]any) error {
		raw, _ := json.Marshal(a)
		res := d.Bus.Execute(bus.Request{ServiceArgs: args, ID: id, Type: typ, Target: target, Args: raw, Actor: "controlplane"})
		switch {
		case res.Common.Code < 300, res.Common.ErrorCode == "record_not_found", res.Common.ErrorCode == "record_exists", hasProblem(res.Problems, "record_exists"):
			return nil
		}
		return log.Code("report_refused").Errorf("cannot keep %s of %s: %s", target, t.Key(), res.Common.Message)
	}
	for id, v := range want {
		if have[id] == nil {
			if err := do("ctl-backup-"+id, "record.create", id, map[string]any{"entity": EntityBackup, "values": v}); err != nil {
				return err
			}
		}
	}
	for id, r := range have {
		if str(r, "host") == t.ID && want[id] == nil {
			if err := do("ctl-backup-gone-"+id, "record.delete", id, map[string]any{"entity": EntityBackup}); err != nil {
				return err
			}
		}
	}

	if len(rep.Settings) == 0 {
		return nil
	}
	// What it does not say now (the next time, while a backup runs) stays
	reported := map[string]any{"applied": rep.Settings}
	if rep.Account != "" {
		reported["account"] = rep.Account
	}
	if rep.SettingsAt != nil {
		reported["appliedAt"] = rep.SettingsAt.UTC()
	}
	if rep.NextAt != nil {
		reported["nextAt"] = rep.NextAt.UTC()
	}
	cur, _, err := data.Get(args, d.Data, EntityBackupSettings, t.ID)
	if err != nil {
		return log.Wrap(err)
	}
	if cur == nil {
		// The first report: the settings start as what the host uses
		v := map[string]any{"name": str(host, "name"), "host": t.ID, "secondRegion": true, "drillMonths": 3}
		for _, k := range backupSettings {
			if s, ok := rep.Settings[k]; ok && s != nil && s != "" {
				v[k] = s
			}
		}
		for k, s := range reported {
			v[k] = s
		}
		return do("ctl-backup-settings-"+t.ID, "record.create", t.ID, map[string]any{"entity": EntityBackupSettings, "values": v})
	}
	return amend(ctx, d, EntityBackupSettings, t.ID, "ctl-backup-applied-"+t.ID, func(map[string]json.RawMessage) map[string]any { return reported })
}
