package collect

import (
	"context"
	"regexp"
	"strings"

	"github.com/SgtFlame/foundation/backend/features/metrics"
)

var (
	ctCPU      = metrics.Read("axiom_container_cpu_seconds_total", "Processor time of each container, by what it went to (type: user, system).", "container", "type")
	ctMemory   = metrics.Read("axiom_container_memory_bytes", "Memory of each container (type: limit; available; rss, what its programs hold; cached; swap).", "container", "type")
	ctOOM      = metrics.Read("axiom_container_oom_kills_total", "Programs killed in each container because it had no memory left.", "container")
	ctRead     = metrics.Read("axiom_container_disk_read_bytes_total", "Read from disk by each container.", "container")
	ctWritten  = metrics.Read("axiom_container_disk_written_bytes_total", "Written to disk by each container.", "container")
	ctReceived = metrics.Read("axiom_container_network_received_bytes_total", "Received by each container.", "container")
	ctSent     = metrics.Read("axiom_container_network_sent_bytes_total", "Sent by each container.", "container")
	ctProcs    = metrics.Read("axiom_container_processes", "Processes in each container.", "container")
)

// ours is where one of LXD's metrics goes: a reading and its type label.
type ours struct {
	r metrics.Reading
	t string
}

var fromLXD = map[string]ours{
	"lxd_memory_MemTotal_bytes":        {ctMemory, "limit"},
	"lxd_memory_MemAvailable_bytes":    {ctMemory, "available"},
	"lxd_memory_RSS_bytes":             {ctMemory, "rss"},
	"lxd_memory_Cached_bytes":          {ctMemory, "cached"},
	"lxd_memory_Swap_bytes":            {ctMemory, "swap"},
	"lxd_memory_OOM_kills_total":       {ctOOM, ""},
	"lxd_disk_read_bytes_total":        {ctRead, ""},
	"lxd_disk_written_bytes_total":     {ctWritten, ""},
	"lxd_network_receive_bytes_total":  {ctReceived, ""},
	"lxd_network_transmit_bytes_total": {ctSent, ""},
	"lxd_procs_total":                  {ctProcs, ""},
}

var (
	sample = regexp.MustCompile(`^([a-zA-Z_:][a-zA-Z0-9_:]*)(?:\{(.*)\})? (\S+)`)
	label  = regexp.MustCompile(`([a-zA-Z_][a-zA-Z0-9_]*)="((?:[^"\\]|\\.)*)"`)
)

// samples reads Prometheus' text format.
func samples(text string, each func(name string, labels map[string]string, v float64)) {
	for l := range strings.Lines(text) {
		f := sample.FindStringSubmatch(l)
		if f == nil {
			continue
		}
		v, ok := number(f[3])
		if !ok {
			continue
		}
		labels := map[string]string{}
		for _, x := range label.FindAllStringSubmatch(f[2], -1) {
			labels[x[1]] = x[2]
		}
		each(f[1], labels, v)
	}
}

// containers sums LXD's own figures over processors, disks and interfaces.
func (m *Machine) containers(ctx context.Context, b *metrics.Batch) error {
	text, err := m.Containers(ctx)
	if err != nil {
		return err
	}
	type key struct {
		r         metrics.Reading
		container string
		t         string
	}
	sum := map[string]float64{}
	keys := map[string]key{}
	samples(text, func(name string, l map[string]string, v float64) {
		container := l["name"]
		if container == "" || l["device"] == "lo" {
			return
		}
		if p := l["project"]; p != "" && p != "default" {
			container = p + "/" + container
		}
		o, ok := fromLXD[name]
		if name == "lxd_cpu_seconds_total" && (l["mode"] == "user" || l["mode"] == "system") {
			o, ok = ours{ctCPU, l["mode"]}, true
		}
		if !ok {
			return
		}
		k := name + "\x00" + container + "\x00" + o.t
		keys[k] = key{o.r, container, o.t}
		sum[k] += v
	})
	for k, x := range keys {
		if x.t != "" {
			b.Put(x.r, sum[k], x.container, x.t)
		} else {
			b.Put(x.r, sum[k], x.container)
		}
	}
	return nil
}
