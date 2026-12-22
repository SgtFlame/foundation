package collect

import (
	"context"
	"os/exec"
	"strings"
	"time"

	"github.com/SgtFlame/foundation/backend/features/metrics"
)

var (
	up            = metrics.Read("axiom_up", "1 while a unit runs and its health check passes, else 0; a unit that runs once is 1 unless its last run failed.", "unit")
	unitRestarts  = metrics.Read("axiom_unit_restarts_total", "Times systemd started a unit again after it stopped by itself.", "unit")
	unitUptime    = metrics.Read("axiom_unit_uptime_seconds", "How long a unit has been running.", "unit")
	unitMemory    = metrics.Read("axiom_unit_memory_bytes", "Memory of a unit's programs.", "unit")
	unitsFailed   = metrics.Read("axiom_units_failed", "Units of any kind that systemd calls failed on the machine.")
	pkgsWaiting   = metrics.Read("axiom_packages_waiting", "Packages with a newer version to install, by kind (type: security, other).", "type")
	restartNeeded = metrics.Read("axiom_restart_needed", "1 while an installed update waits for the machine to restart.")
)

// watched are the units measured where they are found. Everything else is
// only in axiom_units_failed.
var watched = []string{
	"axiom*.service", "nats-server.service", "vault.service", "postgresql@*.service",
	"victoria-logs.service", "victoria-metrics.service", "nginx.service", "snap.lxd.daemon.service",
}

func (m *Machine) units(ctx context.Context, b *metrics.Batch) error {
	out, err := m.Run(ctx, "systemctl", append([]string{"show", "--timestamp=unix",
		"--property=Id,LoadState,UnitFileState,Type,ActiveState,NRestarts,ActiveEnterTimestamp,MemoryCurrent"}, watched...)...)
	if err != nil {
		return err
	}
	var health map[string]string
	if m.Health != nil {
		health = m.Health(ctx)
	}
	seen := map[string]bool{}
	for _, block := range strings.Split(out, "\n\n") {
		p := map[string]string{}
		for l := range strings.Lines(block) {
			if k, v, ok := strings.Cut(strings.TrimSpace(l), "="); ok {
				p[k] = v
			}
		}
		unit, running := strings.TrimSuffix(p["Id"], ".service"), p["ActiveState"] == "active"
		if unit == "" || p["LoadState"] != "loaded" || seen[unit] ||
			!running && p["ActiveState"] != "failed" && p["UnitFileState"] == "disabled" {
			continue
		}
		seen[unit] = true
		ok := running
		if p["Type"] == "oneshot" {
			ok = p["ActiveState"] != "failed"
		}
		if h := health[unit]; h != "" && h != "up" {
			ok = false
		}
		b.Bool(up, ok, unit)
		if v, ok := number(p["NRestarts"]); ok {
			b.Put(unitRestarts, v, unit)
		}
		if at, ok := number(strings.TrimPrefix(p["ActiveEnterTimestamp"], "@")); ok && running {
			b.Put(unitUptime, max(0, float64(time.Now().Unix())-at), unit)
		}
		// "[not set]", or 2^64-1 on older ones
		if v, ok := number(p["MemoryCurrent"]); ok && v < 1<<60 {
			b.Put(unitMemory, v, unit)
		}
	}
	for unit, h := range health { // a unit systemd does not know is not up
		if !seen[unit] {
			b.Bool(up, h == "up", unit)
		}
	}
	out, err = m.Run(ctx, "systemctl", "list-units", "--state=failed", "--plain", "--no-legend", "--no-pager")
	if err != nil {
		return err
	}
	n := 0
	for l := range strings.Lines(out) {
		if strings.TrimSpace(l) != "" {
			n++
		}
	}
	b.Put(unitsFailed, float64(n))
	return nil
}

// packages asks apt what it would upgrade, changing nothing. The lists it
// asks are the machine's own, which Ubuntu brings up to date daily.
func (m *Machine) packages(ctx context.Context, b *metrics.Batch) error {
	b.Bool(restartNeeded, m.here("/var/run/reboot-required") || m.here("/run/reboot-required"))
	if !m.here("/usr/bin/apt-get") {
		return nil
	}
	out, err := m.Run(ctx, "apt-get", "--simulate", "-o", "Debug::NoLocking=true", "dist-upgrade")
	if err != nil {
		return err
	}
	security, other := 0, 0
	for l := range strings.Lines(out) {
		if !strings.HasPrefix(l, "Inst ") {
			continue
		}
		if strings.Contains(l, "-security") {
			security++
		} else {
			other++
		}
	}
	b.Put(pkgsWaiting, float64(security), "security")
	b.Put(pkgsWaiting, float64(other), "other")
	return nil
}

func run(ctx context.Context, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(cmd.Environ(), "LC_ALL=C")
	out, err := cmd.Output()
	if err != nil {
		return "", log.Wrapf(err, "run %s", name)
	}
	return string(out), nil
}
