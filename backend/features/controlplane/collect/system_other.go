//go:build !linux

package collect

import (
	"errors"
	"time"
)

// axiomd runs on Linux; elsewhere the package only compiles.
func statfs(string) (fsSpace, error)                   { return fsSpace{}, errors.ErrUnsupported }
func adjtime() (offset time.Duration, synced, ok bool) { return 0, false, false }
