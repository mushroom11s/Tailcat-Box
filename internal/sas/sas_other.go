//go:build !windows

package sas

// HandleArgs reports that this process is not the Windows SAS service.
func HandleArgs([]string) bool { return false }

// Trigger is a no-op where Windows is not the host.
func Trigger() {}
