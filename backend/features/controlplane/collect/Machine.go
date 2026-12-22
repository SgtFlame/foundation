package collect

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/SgtFlame/foundation/backend/features/metrics"
)

var (
	cpuSeconds  = metrics.Read("axiom_machine_cpu_seconds_total", "Processor time of the machine, all processors together, by what it went to (type: user, system, iowait, steal, idle, other).", "type")
	cpus        = metrics.Read("axiom_machine_cpus", "Processors the machine has.")
	load        = metrics.Read("axiom_machine_load", "Processes running or waiting to, averaged over 1, 5 and 15 minutes (type: 1m, 5m, 15m).", "type")
	memory      = metrics.Read("axiom_machine_memory_bytes", "Memory of the machine (type: total; available, what programs can still take; swap_total; swap_free).", "type")
	oomKills    = metrics.Read("axiom_machine_oom_kills_total", "Programs the machine killed because it had no memory left.")
	pressure    = metrics.Read("axiom_machine_pressure_seconds_total", "Time in which programs waited for something scarce (type: cpu_some, memory_some, memory_full, io_some, io_full; full is when all of them did).", "type")
	uptime      = metrics.Read("axiom_machine_uptime_seconds", "How long the machine has been on.")
	diskSize    = metrics.Read("axiom_disk_size_bytes", "Size of each file system.", "mount")
	diskFree    = metrics.Read("axiom_disk_free_bytes", "Space left on each file system for programs that are not root's.", "mount")
	filesFree   = metrics.Read("axiom_disk_files_free", "Files that can still be made on each file system.", "mount")
	diskRead    = metrics.Read("axiom_disk_read_bytes_total", "Read from each disk.", "device")
	diskWritten = metrics.Read("axiom_disk_written_bytes_total", "Written to each disk.", "device")
	diskBusy    = metrics.Read("axiom_disk_busy_seconds_total", "Time each disk was doing anything.", "device")
	netReceived = metrics.Read("axiom_network_received_bytes_total", "Received on each network interface.", "device")
	netSent     = metrics.Read("axiom_network_sent_bytes_total", "Sent on each network interface.", "device")
	netErrors   = metrics.Read("axiom_network_errors_total", "Packets lost or damaged on each network interface.", "device")
	clockOffset = metrics.Read("axiom_clock_offset_seconds", "How far the machine's clock was from the right time when it was last compared.")
	clockSynced = metrics.Read("axiom_clock_synchronized", "1 while the machine's clock is kept right over the network.")
)

// cpuTypes are /proc/stat's columns; guests' time is in user's already.
var cpuTypes = []string{"user", "user", "system", "idle", "iowait", "other", "other", "steal"}

// machine reads /proc and the file systems.
func (m *Machine) machine(_ context.Context, b *metrics.Batch) error {
	var bad errs
	each := func(path string, line func(f []string)) {
		text, err := m.read(path)
		bad.add(err)
		for l := range strings.Lines(text) {
			if f := strings.Fields(l); len(f) > 0 {
				line(f)
			}
		}
	}
	put := func(r metrics.Reading, text string, by float64, labels ...string) {
		if v, ok := number(text); ok {
			b.Put(r, v*by, labels...)
		}
	}

	n := 0
	each("/proc/stat", func(f []string) {
		switch {
		case f[0] == "cpu":
			sum := map[string]float64{}
			for i, t := range cpuTypes {
				if i+1 < len(f) {
					v, _ := number(f[i+1])
					sum[t] += v
				}
			}
			for t, v := range sum {
				b.Put(cpuSeconds, v/100, t) // USER_HZ
			}
		case strings.HasPrefix(f[0], "cpu"):
			n++
		}
	})
	if n > 0 {
		b.Put(cpus, float64(n))
	}
	each("/proc/loadavg", func(f []string) {
		for i, t := range []string{"1m", "5m", "15m"} {
			if i < len(f) {
				put(load, f[i], 1, t)
			}
		}
	})
	each("/proc/uptime", func(f []string) { put(uptime, f[0], 1) })
	kinds := map[string]string{"MemTotal:": "total", "MemAvailable:": "available", "SwapTotal:": "swap_total", "SwapFree:": "swap_free"}
	each("/proc/meminfo", func(f []string) {
		if t := kinds[f[0]]; t != "" && len(f) > 1 {
			put(memory, f[1], 1024, t)
		}
	})
	each("/proc/vmstat", func(f []string) {
		if f[0] == "oom_kill" && len(f) > 1 {
			put(oomKills, f[1], 1)
		}
	})
	if m.here("/proc/pressure") { // some kernels keep none
		for _, what := range []string{"cpu", "memory", "io"} {
			each("/proc/pressure/"+what, func(f []string) {
				if what == "cpu" && f[0] == "full" {
					return
				}
				if v, ok := strings.CutPrefix(f[len(f)-1], "total="); ok {
					put(pressure, v, 1e-6, what+"_"+f[0])
				}
			})
		}
	}
	each("/proc/diskstats", func(f []string) {
		// Whole disks only: partitions are counted in theirs
		if len(f) < 13 || strings.HasPrefix(f[2], "loop") || strings.HasPrefix(f[2], "ram") || !m.here("/sys/block/"+strings.ReplaceAll(f[2], "/", "!")) {
			return
		}
		put(diskRead, f[5], 512, f[2])
		put(diskWritten, f[9], 512, f[2])
		put(diskBusy, f[12], 1e-3, f[2])
	})
	text, err := m.read("/proc/net/dev")
	bad.add(err)
	for l := range strings.Lines(text) {
		dev, rest, ok := strings.Cut(l, ":")
		f := strings.Fields(rest)
		dev = strings.TrimSpace(dev)
		// a container's end comes and goes with it: LXD's metrics have it
		if !ok || len(f) < 12 || dev == "lo" || strings.HasPrefix(dev, "veth") {
			continue
		}
		put(netReceived, f[0], 1, dev)
		put(netSent, f[8], 1, dev)
		sum := 0.0
		for _, i := range []int{2, 3, 10, 11} {
			v, _ := number(f[i])
			sum += v
		}
		b.Put(netErrors, sum, dev)
	}
	bad.add(m.disks(b))
	if offset, synced, ok := clock(); ok && m.Root == "" {
		b.Put(clockOffset, offset.Seconds())
		b.Bool(clockSynced, synced)
	}
	return bad.err()
}

// fileSystems are those that keep things; the rest are the kernel's.
var fileSystems = map[string]bool{"ext2": true, "ext3": true, "ext4": true, "xfs": true, "btrfs": true, "zfs": true, "vfat": true, "f2fs": true}

func (m *Machine) disks(b *metrics.Batch) error {
	text, err := m.read("/proc/mounts")
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	var bad errs
	for l := range strings.Lines(text) {
		f := strings.Fields(l)
		// the first mount of a device is its own; others are views of it
		if len(f) < 3 || !fileSystems[f[2]] || seen[f[0]] {
			continue
		}
		seen[f[0]] = true
		mount := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\134`, `\`).Replace(f[1])
		s, err := space(filepath.Join("/", m.Root, mount))
		if err != nil {
			bad.add(fmt.Errorf("%s: %w", mount, err))
			continue
		}
		b.Put(diskSize, s.size, mount)
		b.Put(diskFree, s.free, mount)
		if s.files > 0 { // btrfs and zfs have no such limit
			b.Put(filesFree, s.filesFree, mount)
		}
	}
	return bad.err()
}

type fsSpace struct{ size, free, files, filesFree float64 }

// Replaced in tests.
var (
	space = statfs
	clock = func() (offset time.Duration, synced, ok bool) { return adjtime() }
)

// Space is a file system's size and what is free of it, in bytes.
func Space(path string) (total, free uint64, err error) {
	s, err := statfs(path)
	return uint64(s.size), uint64(s.free), err
}
