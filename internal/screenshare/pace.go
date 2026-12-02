package screenshare

import (
	"errors"
	"time"
)

// ErrUnavailable means this system cannot grab the desktop silently.
var ErrUnavailable = errors.New("screen grab is unavailable")

// pace matches the remote desktop loop: a fast grab stays near 60 fps,
// a slow one near 30 fps.
func pace(elapsed time.Duration) time.Duration {
	target := 33 * time.Millisecond
	if elapsed < 12*time.Millisecond {
		target = 16 * time.Millisecond
	}
	wait := target - elapsed
	if wait < time.Millisecond {
		return time.Millisecond
	}
	return wait
}
