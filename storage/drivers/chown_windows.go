//go:build windows

package graphdriver

import (
	"os"
	"syscall"

	"go.podman.io/storage/pkg/idtools"
)

type platformChowner struct{}

func newLChowner() *platformChowner {
	return &platformChowner{}
}

func (*platformChowner) restoreParentMtimes() error { return nil }

func (c *platformChowner) LChown(path string, info os.FileInfo, toHost, toContainer *idtools.IDMappings) error {
	return &os.PathError{Op: "lchown", Path: path, Err: syscall.EWINDOWS}
}
