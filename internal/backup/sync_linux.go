package backup

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

// syncTree makes everything restored under dir durable. syncfs flushes the
// whole file system in one call. Where it's refused, as under some seccomp
// profiles, each file and directory is fsynced instead.
func syncTree(dir string) error {
	handle, err := os.Open(dir)
	if err != nil {
		return err
	}
	err = unix.Syncfs(int(handle.Fd()))
	closeErr := handle.Close()
	if errors.Is(err, unix.ENOSYS) || errors.Is(err, unix.EPERM) {
		return syncEach(dir)
	}
	return errors.Join(err, closeErr)
}
