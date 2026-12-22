package monitoring

import (
	"context"
	"os"
	"runtime"
	"runtime/debug"
	rtm "runtime/metrics"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/SgtFlame/foundation/backend/features/db"
	"github.com/SgtFlame/foundation/backend/features/metrics"
)

// This process, as it runs (forge 72b-2). A start time that moves is a
// restart; memory or goroutines that only climb are a leak.
var (
	info       = metrics.Read("axiom_process_info", "The release this process runs, as the label version; always 1.", "version")
	started    = metrics.Read("axiom_process_start_seconds", "When this process started, in seconds since 1970.")
	cpu        = metrics.Read("axiom_process_cpu_seconds_total", "Processor time this process used.")
	resident   = metrics.Read("axiom_process_memory_bytes", "Memory this process holds, as the machine counts it.")
	heap       = metrics.Read("axiom_process_heap_bytes", "Memory in use by this process's own data.")
	goroutines = metrics.Read("axiom_process_goroutines", "Pieces of work this process has going at once, waiting ones included.")
	gcs        = metrics.Read("axiom_process_gc_total", "Times this process cleared unused memory.")
	gcPause    = metrics.Read("axiom_process_gc_pause_seconds_total", "The time everything in this process stood still for clearing unused memory, together.")
	openFiles  = metrics.Read("axiom_process_open_files", "Files and connections this process has open.")
	fileLimit  = metrics.Read("axiom_process_open_files_limit", "The most files and connections this process may have open.")

	startTime = time.Now()
)

// Collect reads what is not counted as it happens: the process itself and
// its databases' connections.
func Collect(_ context.Context, b *metrics.Batch) {
	b.Put(info, 1, version())
	b.Put(started, float64(startTime.Unix()))
	var u syscall.Rusage
	if syscall.Getrusage(syscall.RUSAGE_SELF, &u) == nil {
		b.Put(cpu, time.Duration(u.Utime.Nano()+u.Stime.Nano()).Seconds())
	}
	if text, err := os.ReadFile("/proc/self/statm"); err == nil {
		if f := strings.Fields(string(text)); len(f) > 1 {
			pages, _ := strconv.ParseFloat(f[1], 64)
			b.Put(resident, pages*float64(os.Getpagesize()))
		}
	}
	// Read without stopping the process, as runtime.ReadMemStats would
	s := []rtm.Sample{{Name: "/memory/classes/heap/objects:bytes"}, {Name: "/gc/cycles/total:gc-cycles"}}
	rtm.Read(s)
	b.Put(heap, float64(s[0].Value.Uint64()))
	b.Put(gcs, float64(s[1].Value.Uint64()))
	var gc debug.GCStats
	debug.ReadGCStats(&gc)
	b.Put(gcPause, gc.PauseTotal.Seconds())
	b.Put(goroutines, float64(runtime.NumGoroutine()))
	if files, err := os.ReadDir("/proc/self/fd"); err == nil {
		b.Put(openFiles, float64(len(files)))
	}
	var lim syscall.Rlimit
	if syscall.Getrlimit(syscall.RLIMIT_NOFILE, &lim) == nil {
		b.Put(fileLimit, float64(lim.Cur))
	}
	db.Collect(b)
}

func version() string {
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" {
		return bi.Main.Version
	}
	return "unknown"
}
