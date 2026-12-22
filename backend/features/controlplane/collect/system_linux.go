package collect

import (
	"time"

	"golang.org/x/sys/unix"
)

func statfs(path string) (fsSpace, error) {
	var s unix.Statfs_t
	if err := unix.Statfs(path, &s); err != nil {
		return fsSpace{}, err
	}
	size := float64(s.Bsize)
	return fsSpace{size: float64(s.Blocks) * size, free: float64(s.Bavail) * size, files: float64(s.Files), filesFree: float64(s.Ffree)}, nil
}

// adjtime asks the kernel how well its clock is kept.
func adjtime() (offset time.Duration, synced, ok bool) {
	var x unix.Timex
	if _, err := unix.Adjtimex(&x); err != nil {
		return 0, false, false
	}
	unit := time.Microsecond
	if x.Status&unix.STA_NANO != 0 {
		unit = time.Nanosecond
	}
	return time.Duration(x.Offset) * unit, x.Status&unix.STA_UNSYNC == 0, true
}
