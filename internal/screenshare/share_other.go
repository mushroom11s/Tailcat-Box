//go:build !windows

package screenshare

import "context"

// Start is the Windows desktop grab. Other systems keep the browser capture.
func Start(context.Context) error { return ErrUnavailable }

// Stop ends a grab this process started.
func Stop() {}
