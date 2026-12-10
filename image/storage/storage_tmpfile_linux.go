//go:build linux && !containers_image_storage_stub

package storage

import (
	"os"

	"golang.org/x/sys/unix"
)

// openAnonymousTempFile returns an unnamed temporary file created with O_TMPFILE in dir,
// or an error if dir does not exist or its file system does not support O_TMPFILE.
func openAnonymousTempFile(dir string) (*os.File, error) {
	return os.OpenFile(dir, unix.O_TMPFILE|unix.O_RDWR|unix.O_CLOEXEC|unix.O_EXCL, 0o600)
}
