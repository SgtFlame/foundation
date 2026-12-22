package daemon

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

// BackupReportFile is what the host's backup.sh keeps of its backups and
// settings (controlplane.BackupReport); a host without backups has none.
var BackupReportFile = "/var/lib/axiom-backup/report.json"

// BackupTimer is the systemd timer that takes them.
const BackupTimer = "axiom-backup.timer"

// Backups reads a host's backup report for its facts (forge 23d-7c), with
// when the timer next elapses.
type Backups struct {
	mu   sync.Mutex
	at   time.Time // the report's modification time
	next time.Time
	// Next asks systemd (in tests, a stand-in); zero while it cannot say,
	// as while a backup runs.
	Next func(ctx context.Context) time.Time
}

// Facts is the report, or nil.
func (b *Backups) Facts(ctx context.Context) map[string]any {
	st, err := os.Stat(BackupReportFile)
	if err != nil {
		return nil
	}
	raw, err := os.ReadFile(BackupReportFile)
	if err != nil {
		return nil
	}
	var f map[string]any
	if json.Unmarshal(raw, &f) != nil || f == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if !st.ModTime().Equal(b.at) || !b.next.After(time.Now()) {
		ask := b.Next
		if ask == nil {
			ask = nextElapse
		}
		b.at, b.next = st.ModTime(), ask(ctx)
	}
	if !b.next.IsZero() {
		f["nextAt"] = b.next.UTC().Format(time.RFC3339)
	}
	return f
}

func nextElapse(ctx context.Context) time.Time {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "systemctl", "show", BackupTimer, "--property=NextElapseUSecRealtime", "--value", "--timestamp=unix").Output()
	if err != nil {
		return time.Time{}
	}
	return parseElapse(string(out))
}

// parseElapse reads systemd's @<seconds>; zero for none.
func parseElapse(out string) time.Time {
	s, err := strconv.ParseInt(strings.TrimPrefix(strings.TrimSpace(out), "@"), 10, 64)
	if err != nil || s <= 0 {
		return time.Time{}
	}
	return time.Unix(s, 0)
}
