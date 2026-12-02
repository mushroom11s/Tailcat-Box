//go:build !windows && !darwin

package screenwin

// CloseAll is a no-op where popups are ordinary browser windows.
func CloseAll() {}
