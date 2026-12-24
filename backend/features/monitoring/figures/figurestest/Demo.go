// Package figurestest makes up a deployment's figures, for tests, walks and
// screenshots of the monitoring pages (forge 72c-1): one machine with five
// containers and four tenants, a working day's load, a release a few hours
// ago, and a slow quarter of an hour that passed.
package figurestest

import (
	"bytes"
	"fmt"
	"hash/fnv"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"
)

// The machines, as their records are called.
const Host = "host_westus2_main_1"

// Machine is a container's record id.
func Machine(container string) string {
	return "instance_westus2_" + container + "_" + container + "_1"
}

// Demo makes the figures, in the order of time.
type Demo struct {
	// Now is the time the story is told from: the release is five and a
	// half hours before it, the slow time began three hours before it.
	Now time.Time
	// Broken are parts that do not work: vault, postgres, monitor, web,
	// axiom, nats; "behind" makes a follower fall behind, and "silent:" and
	// one of them sends nothing of it.
	Broken map[string]bool
	// Tenants are the four tenants' ids; 1, 4, 5 and 6 when left out.
	Tenants []string

	at    time.Time
	sums  map[string]float64
	out   bytes.Buffer
	since time.Time // when something fell behind
}

// Times are when to take figures so that a week, a day and an hour can be
// drawn without making up more than is shown.
func (d *Demo) Times() []time.Time {
	var out []time.Time
	now := d.Now.Truncate(15 * time.Second)
	for t := now.Add(-8 * 24 * time.Hour); !t.After(now); {
		out = append(out, t)
		switch left := now.Sub(t); {
		case left > 50*time.Hour: // a day and the one before it closely
			t = t.Add(5 * time.Minute)
		case left > 3*time.Hour:
			t = t.Add(time.Minute)
		default:
			t = t.Add(15 * time.Second)
		}
	}
	return out
}

func noise(name string, t time.Time, every time.Duration) float64 { // 0 to 1, smooth
	at := func(n int64) float64 {
		h := fnv.New64a()
		fmt.Fprint(h, name, n)
		x := h.Sum64()
		x ^= x >> 33
		x *= 0xff51afd7ed558ccd
		x ^= x >> 33
		return float64(x%10007) / 10007
	}
	n := t.UnixNano() / int64(every)
	f := float64(t.UnixNano()%int64(every)) / float64(every)
	f = f * f * (3 - 2*f)
	return at(n)*(1-f) + at(n+1)*f
}

func bump(t, middle time.Time, wide time.Duration) float64 {
	x := t.Sub(middle).Seconds() / wide.Seconds()
	return math.Exp(-x * x)
}

// load is how busy Axiom is, 0 to 1: people in two time zones, with fewer
// at the weekend.
func load(t time.Time) float64 {
	h := math.Mod(float64(t.Unix())/3600, 24)
	near := func(at, wide float64) float64 {
		x := math.Abs(h - at)
		x = min(x, 24-x) / wide
		return math.Exp(-x * x)
	}
	l := 0.10 + 0.72*near(16.5, 3.4) + 0.42*near(21.5, 2.2) + 0.30*near(9, 2.4) - 0.16*near(18.6, 0.6)
	if wd := t.UTC().Weekday(); wd == time.Saturday || wd == time.Sunday {
		l *= 0.35
	}
	return l * (0.86 + 0.28*noise("load", t, 11*time.Minute))
}

func (d *Demo) put(name string, v float64, labels ...string) {
	d.out.WriteString(name)
	for i := 0; i+1 < len(labels); i += 2 {
		if labels[i+1] == "" {
			continue
		}
		if i == 0 {
			d.out.WriteByte('{')
		} else {
			d.out.WriteByte(',')
		}
		fmt.Fprintf(&d.out, "%s=%q", labels[i], labels[i+1])
	}
	if len(labels) > 0 {
		d.out.WriteByte('}')
	}
	fmt.Fprintf(&d.out, " %.6g %d\n", v, d.at.UnixMilli())
}

// grow counts perSecond more since the last time.
func (d *Demo) grow(name string, perSecond, passed float64, labels ...string) {
	key := name + strings.Join(labels, "\x00")
	d.sums[key] += max(perSecond, 0) * passed
	fmt.Fprint(&d.out, name, "{")
	for i := 0; i+1 < len(labels); i += 2 {
		if i > 0 {
			d.out.WriteByte(',')
		}
		fmt.Fprintf(&d.out, "%s=%q", labels[i], labels[i+1])
	}
	fmt.Fprintf(&d.out, "} %.12g %d\n", d.sums[key], d.at.UnixMilli())
}

// times counts work that takes about middle seconds, a few of it much
// longer, in the buckets VictoriaMetrics' own histograms have.
func (d *Demo) times(name string, perSecond, passed, middle float64, labels ...string) {
	for _, p := range []struct{ share, of float64 }{{0.35, 0.6}, {0.35, 1}, {0.2, 1.8}, {0.06, 3.2}, {0.04, 6}} {
		i := math.Floor(math.Log10(middle*p.of) * 18)
		r := fmt.Sprintf("%.3e...%.3e", math.Pow(10, i/18), math.Pow(10, (i+1)/18))
		d.grow(name+"_bucket", perSecond*p.share, passed, append(slices.Clone(labels), "vmrange", r)...)
	}
	d.grow(name+"_sum", perSecond*middle*1.2, passed, labels...)
	d.grow(name+"_count", perSecond, passed, labels...)
}

// At is the figures at t, as text VictoriaMetrics takes; call it with later
// and later times.
func (d *Demo) At(t time.Time) []byte {
	if d.sums == nil {
		d.sums = map[string]float64{}
	}
	passed := 0.0
	if !d.at.IsZero() {
		passed = t.Sub(d.at).Seconds()
	}
	d.at = t
	d.out.Reset()
	broken := func(what string) bool { return d.Broken[what] }
	silent := func(what string) bool { return d.Broken["silent:"+what] }
	l := load(t)
	slow := bump(t, d.Now.Add(-3*time.Hour), 9*time.Minute)
	release := d.Now.Add(-5*time.Hour - 30*time.Minute).Truncate(15 * time.Second)
	pause := t.After(release.Add(-time.Minute)) && t.Before(release)
	n := func(name string) float64 { return 0.8 + 0.4*noise(name, t, 4*time.Minute) }
	yes := func(ok bool) float64 {
		if ok {
			return 1
		}
		return 0
	}
	// Requests stop where Axiom does
	work := l
	if pause || broken("axiom") || broken("nats") {
		work = 0
	}

	host := Host
	up := func(machine, unit string, ok bool) {
		d.put("axiom_up", yes(ok), "machine", machine, "unit", unit)
		if ok {
			d.put("axiom_unit_memory_bytes", unitMemory[unit]*n("mem"+unit), "machine", machine, "unit", unit)
			d.put("axiom_unit_uptime_seconds", t.Sub(d.Now.Add(-19*24*time.Hour)).Seconds(), "machine", machine, "unit", unit)
		}
		d.put("axiom_unit_restarts_total", 0, "machine", machine, "unit", unit)
	}

	// The machine
	d.put("axiom_machine_uptime_seconds", t.Sub(d.Now.Add(-19*24*time.Hour)).Seconds(), "machine", host)
	d.put("axiom_machine_cpus", 4, "machine", host)
	busy := 4 * (0.05 + 0.44*work*n("cpu") + 0.25*slow)
	d.grow("axiom_machine_cpu_seconds_total", busy*0.78, passed, "machine", host, "type", "user")
	d.grow("axiom_machine_cpu_seconds_total", busy*0.18, passed, "machine", host, "type", "system")
	d.grow("axiom_machine_cpu_seconds_total", busy*0.04+0.3*slow, passed, "machine", host, "type", "iowait")
	d.grow("axiom_machine_cpu_seconds_total", 4-busy*1-0.3*slow, passed, "machine", host, "type", "idle")
	const gb = 1 << 30
	used := (5.1 + 3.6*l + 0.5*noise("mem", t, 40*time.Minute)) * gb
	d.put("axiom_machine_memory_bytes", 16*gb, "machine", host, "type", "total")
	d.put("axiom_machine_memory_bytes", 16*gb-used, "machine", host, "type", "available")
	days := t.Sub(d.Now).Hours() / 24
	free := (128 - 54 - 1.55*days) * gb
	d.put("axiom_disk_size_bytes", 128*gb, "machine", host, "mount", "/")
	d.put("axiom_disk_free_bytes", free, "machine", host, "mount", "/")
	d.grow("axiom_disk_read_bytes_total", 1e6*(0.3+6*work*n("r")+40*slow), passed, "machine", host, "device", "sda")
	d.grow("axiom_disk_written_bytes_total", 1e6*(0.8+9*work*n("w")+20*slow), passed, "machine", host, "device", "sda")
	d.grow("axiom_network_received_bytes_total", 1e6*(0.05+1.4*work*n("in")), passed, "machine", host, "device", "eth0")
	d.grow("axiom_network_sent_bytes_total", 1e6*(0.08+4.8*work*n("out")), passed, "machine", host, "device", "eth0")
	d.grow("axiom_machine_oom_kills_total", 0, passed, "machine", host)
	d.put("axiom_packages_waiting", 3, "machine", host, "type", "other")
	d.put("axiom_packages_waiting", 0, "machine", host, "type", "security")
	d.put("axiom_restart_needed", 0, "machine", host)
	for _, c := range []struct {
		name        string
		cpu, memory float64
		unit        string
	}{{"axiom", 0.55, 2.1, "axiom-serve"}, {"nats", 0.2, 0.62, "nats-server"}, {"postgres", 0.17, 1.35, "postgresql@16-main"}, {"monitor", 0.06, 0.58, ""}, {"vault", 0.02, 0.21, "vault"}, {"mail", 0.01, 0.06, "axiomd-mail"}} {
		if silent(c.name) {
			continue
		}
		m := Machine(c.name)
		off := broken(c.name)
		share := busy * c.cpu
		if off {
			share = 0.01
		}
		d.grow("axiom_container_cpu_seconds_total", share*0.8, passed, "machine", host, "container", c.name, "type", "user")
		d.grow("axiom_container_cpu_seconds_total", share*0.2, passed, "machine", host, "container", c.name, "type", "system")
		d.put("axiom_container_memory_bytes", c.memory*(0.8+0.5*l)*gb, "machine", host, "container", c.name, "type", "rss")
		d.grow("axiom_container_disk_read_bytes_total", 1e6*(0.01+0.6*work*c.cpu*n(c.name+"r")), passed, "machine", host, "container", c.name)
		d.grow("axiom_container_disk_written_bytes_total", 1e6*(0.05+2*work*c.cpu*n(c.name+"w")), passed, "machine", host, "container", c.name)
		d.grow("axiom_container_network_received_bytes_total", 1e6*(0.02+3*work*c.cpu*n(c.name+"i")), passed, "machine", host, "container", c.name)
		d.grow("axiom_container_network_sent_bytes_total", 1e6*(0.02+4*work*c.cpu*n(c.name+"o")), passed, "machine", host, "container", c.name)
		if c.unit != "" {
			up(m, c.unit, !off)
		} else {
			up(m, "victoria-metrics", true)
			up(m, "victoria-logs", !off)
			up(m, "axiomd-gate", true)
		}
		d.put("axiom_packages_waiting", math.Floor(4*noise(c.name, d.Now, time.Hour)), "machine", m, "type", "other")
	}
	if !silent("web") {
		up(host, "nginx", !broken("web"))
		for _, s := range []struct {
			site string
			of   float64
		}{{"axiom.trafnoai.com", 1}, {"www.trafnoai.com", 0.12}, {"chat.trafnoai.com", 0.3}} {
			r := 26 * work * s.of * n(s.site)
			if broken("web") {
				r = 0
			}
			d.grow("axiom_site_requests_total", r*0.97, passed, "machine", host, "site", s.site, "status", "2xx")
			d.grow("axiom_site_requests_total", r*0.029, passed, "machine", host, "site", s.site, "status", "4xx")
			d.grow("axiom_site_requests_total", r*(0.0008+0.05*slow), passed, "machine", host, "site", s.site, "status", "5xx")
			d.put("axiom_certificate_left_seconds", 61*86400-t.Sub(d.Now).Seconds(), "machine", host, "site", s.site)
		}
	}
	d.put("axiom_backup_ok", 1, "machine", host)
	age := math.Mod(float64(t.Unix()), 6*3600)
	d.put("axiom_backup_age_seconds", age, "machine", host)
	d.put("axiom_backup_size_bytes", 9.4*gb, "machine", host)

	if !silent("vault") {
		d.put("axiom_vault_answers", yes(!broken("vault")), "machine", Machine("vault"))
		if !broken("vault") {
			d.put("axiom_vault_sealed", 0, "machine", Machine("vault"))
			d.put("axiom_vault_answer_seconds", 0.0021*n("vault"), "machine", Machine("vault"))
		}
	}
	if !silent("postgres") && !broken("postgres") {
		pg := Machine("postgres")
		d.put("axiom_postgres_connections", 3+math.Round(14*work+20*slow), "machine", pg, "type", "active")
		d.put("axiom_postgres_connections", 22, "machine", pg, "type", "idle")
		d.put("axiom_postgres_connections_limit", 100, "machine", pg)
		d.put("axiom_postgres_waiting", math.Round(6*slow), "machine", pg)
		d.put("axiom_postgres_longest_transaction_seconds", 0.4+70*slow, "machine", pg)
		for _, db := range []struct {
			name string
			of   float64
		}{{"foundation", 1}, {"app", 0.25}} {
			d.grow("axiom_postgres_transactions_total", (2+190*work*n("tx"))*db.of*(1-0.5*slow), passed, "machine", pg, "database", db.name, "outcome", "committed")
			d.grow("axiom_postgres_transactions_total", 0.05*work*db.of, passed, "machine", pg, "database", db.name, "outcome", "rolled_back")
			d.put("axiom_postgres_size_bytes", (7.2+0.12*days)*db.of*gb, "machine", pg, "database", db.name)
		}
	}
	if !silent("monitor") {
		mon := Machine("monitor")
		d.put("axiom_store_series", 6120+220*l, "machine", mon)
		d.put("axiom_store_size_bytes", (6.1+0.4*days)*gb, "machine", mon, "type", "logs")
		d.put("axiom_store_size_bytes", (1.9+0.08*days)*gb, "machine", mon, "type", "metrics")
		d.grow("axiom_store_received_total", 420, passed, "machine", mon, "type", "metrics")
		d.grow("axiom_store_received_total", 12+160*work, passed, "machine", mon, "type", "logs")
		d.grow("axiom_store_dropped_total", 0, passed, "machine", mon, "type", "logs")
	}

	// NATS, read by Axiom
	if !pause && !broken("nats") && !broken("axiom") && !silent("nats") {
		s := "nats-1"
		d.put("axiom_nats_server_uptime_seconds", t.Sub(d.Now.Add(-19*24*time.Hour)).Seconds(), "server", s)
		d.put("axiom_nats_server_memory_bytes", 0.41*gb*n("nmem"), "server", s)
		d.put("axiom_nats_server_cpu_percent", 6+34*work*n("ncpu"), "server", s)
		d.put("axiom_nats_server_connections", 14, "server", s)
		d.grow("axiom_nats_server_messages_total", 60+1500*work*n("msg"), passed, "server", s, "type", "in")
		d.grow("axiom_nats_server_messages_total", 90+2300*work*n("msg"), passed, "server", s, "type", "out")
		d.grow("axiom_nats_server_bytes_total", 4e4+1.1e6*work*n("msg"), passed, "server", s, "type", "in")
		d.grow("axiom_nats_server_bytes_total", 6e4+1.9e6*work*n("msg"), passed, "server", s, "type", "out")
		d.grow("axiom_nats_server_slow_consumers_total", 0, passed, "server", s)
		d.put("axiom_nats_server_stored_bytes", (11.2+0.5*days)*gb, "server", s, "type", "disk")
		d.put("axiom_nats_server_stored_bytes", 40*gb, "server", s, "type", "disk_limit")
	}
	if pause || broken("axiom") || silent("axiom") {
		return d.out.Bytes()
	}

	// Axiom
	a := "axiom-serve"
	began, version := d.Now.Add(-19*24*time.Hour), "v0.3.8"
	if !t.Before(release) {
		began, version = release, "v0.3.9"
	}
	d.put("axiom_process_start_seconds", float64(began.Unix()), "instance", a)
	d.put("axiom_process_info", 1, "instance", a, "version", version)
	d.put("axiom_process_memory_bytes", (0.9+0.9*l)*gb*n("rss"), "instance", a)
	d.put("axiom_process_goroutines", 4100+900*l, "instance", a)
	people := math.Round(46 * l * (0.94 + 0.12*noise("people", t, 7*time.Minute)))
	d.put("axiom_live_people", people, "instance", a, "type", "member")
	d.put("axiom_live_people", math.Round(people*0.32), "instance", a, "type", "guest")
	d.put("axiom_live_connections", math.Round(people*1.5), "instance", a, "type", "member")
	d.put("axiom_live_connections", math.Round(people*0.35), "instance", a, "type", "guest")
	d.grow("axiom_panics_total", 0, passed, "instance", a)
	for _, r := range routes {
		rate := r.rate * work * n(r.name)
		fail := rate * (r.fail + 0.07*slow)
		d.grow("axiom_request_total", rate-fail, passed, "instance", a, "route", r.name, "outcome", "ok")
		d.grow("axiom_request_total", fail, passed, "instance", a, "route", r.name, "outcome", "5xx")
		d.times("axiom_request_seconds", rate, passed, r.time*(1+7*slow+0.35*l), "instance", a, "route", r.name)
	}
	for _, c := range commands {
		rate := c.rate * work * n(c.name)
		d.grow("axiom_command_total", rate*(1-c.fail), passed, "instance", a, "command", c.name, "outcome", "ok")
		d.grow("axiom_command_total", rate*c.fail, passed, "instance", a, "command", c.name, "outcome", "refused")
		d.times("axiom_command_seconds", rate, passed, c.time*(1+4*slow), "instance", a, "command", c.name)
		d.grow("axiom_projection_folds_total", rate*2.4, passed, "instance", a, "projector", c.projector)
		d.times("axiom_projection_delay_seconds", rate*2.4, passed, 0.006*(1+9*slow), "instance", a, "projector", c.projector)
	}
	for q, r := range map[string]float64{"default": 1.6, "mail": 0.7, "calendar": 0.3, "assignments": 0.12} {
		rate := r * (0.15 + work) * n(q)
		d.grow("axiom_job_total", rate*0.985, passed, "instance", a, "queue", q, "outcome", "ok")
		d.grow("axiom_job_total", rate*0.015, passed, "instance", a, "queue", q, "outcome", "retry")
		d.grow("axiom_job_total", 0, passed, "instance", a, "queue", q, "outcome", "dead")
		d.times("axiom_job_seconds", rate, passed, 0.32, "instance", a, "queue", q)
		d.put("axiom_job_running", math.Round(rate*1.4), "instance", a, "queue", q)
	}
	for app, r := range map[string]float64{"taskboard": 1, "messaging": 1.4, "mail": 0.6, "crmapp": 0.5, "docsapp": 0.45, "calendarapp": 0.3} {
		d.grow("axiom_page_total", 0.4*r*work*n(app), passed, "instance", a, "app", app, "outcome", "ok")
		d.times("axiom_page_seconds", 0.4*r*work, passed, 0.09*(1+4*slow), "instance", a, "app", app)
		d.put("axiom_page_open", math.Round(26*r*l), "instance", a, "app", app)
	}
	// As browsers see it (forge 72e-2): phones wait longer, more so in the
	// slow time
	for app, r := range map[string]struct{ rate, open float64 }{"workbench": {0.1, 1.3}, "taskboard": {1, 0.42}, "messaging": {1.5, 0.38}, "mail": {0.7, 0.55}, "crmapp": {0.5, 0.4}} {
		for screen, s := range map[string]struct{ rate, times float64 }{"desktop": {1, 1}, "phone": {0.4, 2.4}} {
			if app == "crmapp" && screen == "phone" {
				continue
			}
			labels := []string{"instance", a, "app", app, "type", screen}
			with := func(operation string) []string { return append([]string{"operation", operation}, labels...) }
			rate := r.rate * s.rate * work * n(app+screen)
			if app == "workbench" {
				d.times("axiom_browser_seconds", rate*0.3, passed, 1.3*s.times, with("start")...)
				d.times("axiom_browser_seconds", rate*20, passed, 0.045*s.times*(1+3*slow), with("roundtrip")...)
				d.times("axiom_browser_seconds", rate*0.4, passed, 0.27, with("blocked")...)
				d.grow("axiom_browser_events_total", rate*0.06*(1+30*slow), passed, with("break")...)
				d.grow("axiom_browser_events_total", rate*0.02, passed, with("error")...)
				continue
			}
			d.times("axiom_browser_seconds", rate*0.12, passed, r.open*s.times*(1+3*slow), with("open")...)
			d.times("axiom_browser_seconds", rate, passed, 0.14*s.times*(1+5*slow), with("click")...)
		}
	}
	for m, r := range map[string]struct{ rate, time, cost float64 }{"gemini-flash": {0.22, 1.9, 0.0021}, "gemini-flash-lite": {0.3, 0.7, 0.0003}, "claude-sonnet": {0.06, 4.2, 0.019}} {
		rate := r.rate * work * n(m)
		d.grow("axiom_model_total", rate*0.99, passed, "instance", a, "model", m, "outcome", "ok")
		d.grow("axiom_model_total", rate*0.01, passed, "instance", a, "model", m, "outcome", "failed")
		d.times("axiom_model_seconds", rate, passed, r.time, "instance", a, "model", m)
		d.grow("axiom_model_cost_usd_total", rate*r.cost, passed, "instance", a, "model", m)
	}
	for c, r := range map[string]struct {
		op         string
		rate, time float64
	}{"mail.imap": {"messages.list", 0.5, 0.24}, "chat.slack": {"message.post", 0.12, 0.31}, "git.github": {"commit.create", 0.02, 0.6}} {
		d.grow("axiom_connector_calls_total", r.rate*(0.3+work), passed, "instance", a, "type", c, "operation", r.op, "outcome", "ok")
		d.times("axiom_connector_call_seconds", r.rate*(0.3+work), passed, r.time, "instance", a, "type", c)
	}
	for table, r := range map[string]struct{ rate, time float64 }{"records": {58, 0.0021}, "cognition_runs": {9, 0.004}, "usage_records": {1.2, 0.003}, "role_grants": {22, 0.0006}} {
		rate := r.rate * work * n(table)
		d.grow("axiom_database_statements_total", rate, passed, "instance", a, "table", table, "operation", "select", "outcome", "ok")
		d.grow("axiom_database_table_seconds_total", rate*r.time*(1+7*slow), passed, "instance", a, "table", table)
	}
	for db, share := range map[string]float64{"app": 0.25, "tenant": 0.75} {
		d.put("axiom_database_pool_connections", math.Round(1+share*(9*work*n(db+"pool")+14*slow)), "instance", a, "database", db, "type", "busy")
	}
	for kind, share := range map[string]float64{"cpu_some": 0.05 * work, "io_some": 0.03*work + 0.5*slow, "memory_some": 0.002} {
		d.grow("axiom_machine_pressure_seconds_total", share*n(kind), passed, "machine", Host, "type", kind)
	}
	d.times("axiom_database_statement_seconds", 90*work, passed, 0.0019*(1+7*slow), "instance", a, "operation", "select")
	tenants := d.Tenants
	if len(tenants) == 0 {
		tenants = []string{"1", "4", "5", "6"}
	}
	for i, tenant := range tenants {
		of := []float64{0.46, 0.27, 0.18, 0.09}[i]
		tn := of * work * n("t"+tenant)
		d.grow("axiom_command_tenant_total", 11*tn, passed, "instance", a, "tenant", tenant)
		d.grow("axiom_request_tenant_total", 30*tn, passed, "instance", a, "tenant", tenant)
		d.grow("axiom_browser_tenant_clicks_total", tn, passed, "instance", a, "tenant", tenant)
		d.grow("axiom_browser_tenant_click_seconds_total", tn*0.24*(1+4*slow)*n("click"+tenant), passed, "instance", a, "tenant", tenant)
		d.grow("axiom_request_tenant_seconds_total", 1.3*tn, passed, "instance", a, "tenant", tenant)
		d.grow("axiom_job_tenant_total", 2.4*tn, passed, "instance", a, "tenant", tenant)
		d.grow("axiom_model_tenant_cost_usd_total", 0.0019*tn, passed, "instance", a, "tenant", tenant)
		for kind, size := range map[string]float64{"events": 3.1, "projections": 2.2, "files": 4.4, "jobs": 0.05} {
			d.put("axiom_nats_stream_bytes", (size+0.05*days)*of*gb, "tenant", tenant, "type", kind)
			d.put("axiom_nats_stream_messages", size*of*4e5, "tenant", tenant, "type", kind)
			d.grow("axiom_nats_stream_in_total", 14*size*tn, passed, "tenant", tenant, "type", kind)
		}
		waiting := 0.05 + 0.5*noise("wait"+tenant, t, 3*time.Minute)*l + 52*slow*(1-0.2*float64(i))
		if tenant == "1" && broken("behind") {
			if d.since.IsZero() {
				d.since = t.Add(-70 * time.Second)
			}
			waiting = t.Sub(d.since).Seconds()
			d.put("axiom_nats_consumer_pending", 3*waiting, "tenant", tenant, "type", "follower", "consumer", "records.search")
			d.put("axiom_nats_consumer_oldest_seconds", waiting, "tenant", tenant, "type", "follower", "consumer", "records.search")
		} else if tenant == "1" {
			d.since = time.Time{}
		}
		d.put("axiom_nats_oldest_pending_seconds", waiting, "tenant", tenant)
	}
	d.put("axiom_connection_failing", 0, "instance", a, "tenant", "1")
	return d.out.Bytes()
}

// Parts are what Broken may name.
func Parts() []string {
	out := []string{"behind"}
	for _, p := range []string{"axiom", "mail", "monitor", "nats", "postgres", "vault", "web"} {
		out = append(out, p, "silent:"+p)
	}
	slices.Sort(out)
	return out
}

var unitMemory = map[string]float64{"axiom-serve": 1.6e9, "nats-server": 4.2e8, "postgresql@16-main": 9e8, "vault": 1.4e8, "victoria-metrics": 2.6e8, "victoria-logs": 2.2e8, "axiomd-gate": 3.1e7, "axiomd-mail": 2.8e7, "nginx": 4e7}

var routes = []struct {
	name             string
	rate, time, fail float64
}{
	{"POST /api/v1/ui/prefabs/get", 6, 0.011, 0},
	{"GET /api/v1/authz/me", 4.2, 0.004, 0},
	{"POST /api/v1/records/records/find", 3.6, 0.022, 0.001},
	{"GET /api/v1/records/files/:entity/:record/:field/:file", 2.4, 0.031, 0.002},
	{"POST /api/v1/kb/collab/files/open", 0.9, 0.044, 0.003},
	{"POST /api/v1/retrieval/retrieve", 0.35, 0.21, 0.004},
	{"POST /api/v1/records/files/upload", 0.22, 0.38, 0.006},
	{"GET /f/:token", 0.6, 0.018, 0.001},
}

var commands = []struct {
	name, projector  string
	rate, time, fail float64
}{
	{"record.update", "records.record", 4.1, 0.012, 0.004},
	{"nexus.message.post", "app.nexus.unread", 2.6, 0.017, 0.002},
	{"record.create", "records.record", 2.2, 0.014, 0.003},
	{"tasks.task.update", "records.record", 1.3, 0.021, 0.012},
	{"workspace.update", "workspace.list", 0.9, 0.006, 0.02},
	{"crm.deal.moveStage", "records.record", 0.35, 0.024, 0.01},
	{"docs.page.move", "records.record", 0.12, 0.033, 0.03},
	{"bp.updateNode", "cognition.graph", 0.3, 0.019, 0.05},
	{"form.submit", "records.record", 0.18, 0.041, 0.008},
}

// Fill sends the story so far to a VictoriaMetrics.
func (d *Demo) Fill(base string) error {
	var all bytes.Buffer
	for _, t := range d.Times() {
		all.Write(d.At(t))
		if all.Len() > 8<<20 {
			if err := send(base, &all); err != nil {
				return err
			}
		}
	}
	return send(base, &all)
}

// Send sends the figures at t.
func (d *Demo) Send(base string, t time.Time) error { return send(base, bytes.NewBuffer(d.At(t))) }

func send(base string, text *bytes.Buffer) error {
	resp, err := http.Post(base+"/api/v1/import/prometheus", "text/plain", text)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	text.Reset()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("the store answered %s", resp.Status)
	}
	return nil
}
