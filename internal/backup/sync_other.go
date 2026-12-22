//go:build !linux

package backup

// syncTree makes everything restored under dir durable. Without syncfs, each
// file and directory is fsynced, which on macOS is F_FULLFSYNC.
func syncTree(dir string) error { return syncEach(dir) }
