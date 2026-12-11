// Package clock is the one place devshop reads the time, so tests can fix it.
package clock

import "time"

// Now returns the current time in UTC, to the second. Tests may replace it.
var Now = func() time.Time { return time.Now().UTC().Truncate(time.Second) }
