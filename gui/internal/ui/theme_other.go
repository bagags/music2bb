//go:build !windows

package ui

// Gio does not expose a cross-platform system appearance API. Keep the
// existing dark baseline on platforms where the host appearance is unavailable.
func systemPrefersDark() bool { return true }
