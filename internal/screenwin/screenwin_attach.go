//go:build !windows

package screenwin

import "context"

// Attach is a no-op where window.open already has no browser address bar.
func Attach(context.Context) {}
