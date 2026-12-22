package ctl

import "strings"

// Where a daemon sends its machine's logs and metrics (forge 72a-1,
// documentation/Monitoring.md): the monitoring gate listens on every such
// subject, and each daemon may publish only on its own, so the subject
// says whose they are.
const (
	MonitorPutPrefix = "ctl.mon.put."
	MonitorLogs      = "logs"
	MonitorMetrics   = "metrics"
)

// MonitorPut is the subject t sends its logs or metrics on.
func (t Target) MonitorPut(what string) string { return MonitorPutPrefix + t.Key() + "." + what }

// MonitorPutOf reads such a subject.
func MonitorPutOf(subject string) (Target, string, bool) {
	rest, ok := strings.CutPrefix(subject, MonitorPutPrefix)
	i := strings.LastIndexByte(rest, '.')
	if !ok || i < 0 {
		return Target{}, "", false
	}
	what := rest[i+1:]
	t, ok := TargetOfKey(rest[:i])
	return t, what, ok && (what == MonitorLogs || what == MonitorMetrics)
}
