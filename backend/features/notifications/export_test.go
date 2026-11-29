package notifications

import "time"

// SetNow moves the clock purging reads.
func SetNow(f func() time.Time) { now = f }
