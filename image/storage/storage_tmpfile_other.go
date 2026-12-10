//go:build !linux && !containers_image_storage_stub

package storage

import (
	"errors"
	"os"
)

func openAnonymousTempFile(dir string) (*os.File, error) {
	return nil, errors.New("O_TMPFILE is not supported on this platform")
}
