package mailservice

import (
	"testing"
	"time"
)

// SetRecheck has sessions looked at again that often during a test.
func SetRecheck(t *testing.T, every time.Duration) {
	was := recheck
	recheck = every
	t.Cleanup(func() { recheck = was })
}
