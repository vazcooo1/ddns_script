//go:build windows

package setup

// fixSetupPermissions is a no-op on Windows — DPAPI machine-scope and NTFS
// inheritance from %ProgramData%\ddns-service\ ACLs handle access control.
func fixSetupPermissions(_, _ string) error { return nil }
