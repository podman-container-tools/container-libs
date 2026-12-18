//go:build !windows && !darwin

package graphdriver

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"go.podman.io/storage/pkg/idtools"
	"go.podman.io/storage/pkg/system"
)

type inode struct {
	Dev uint64
	Ino uint64
}

type hardlinkTarget struct {
	path     string
	uid, gid int
}

type platformChowner struct {
	mutex sync.Mutex
	// Only track hard links whose ownership changed during the walk.
	inodes map[inode]hardlinkTarget
	// Original mtimes of directories modified by relinking.
	parentMtimes map[string]time.Time
}

func newLChowner() *platformChowner {
	return &platformChowner{
		inodes: make(map[inode]hardlinkTarget),
	}
}

func (c *platformChowner) LChown(path string, info os.FileInfo, toHost, toContainer *idtools.IDMappings) error {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return nil
	}

	i := inode{
		Dev: uint64(st.Dev), //nolint:unconvert
		Ino: st.Ino,
	}

	// Directory hard links are not supported on Linux and the BSDs.
	isHardLink := !info.IsDir() && st.Nlink > 1

	c.mutex.Lock()
	target, found := c.inodes[i]

	// Finish the first chown before using its target, and serialize relinks
	// so they cannot race with the initial parent timestamp lookup.
	if found || isHardLink {
		defer c.mutex.Unlock()
	} else {
		c.mutex.Unlock()
	}

	if found {
		// An in-place chown is visible through every link. With overlay index=off,
		// copy-up can instead leave this name pointing to the lower inode.
		if int(st.Uid) == target.uid && int(st.Gid) == target.gid {
			return nil
		}
		return c.relink(target.path, path)
	}

	// Map an on-disk UID/GID pair from host to container
	// using the first map, then back to the host using the
	// second map.  Skip that first step if they're 0, to
	// compensate for cases where a parent layer should
	// have had a mapped value, but didn't.
	uid, gid := int(st.Uid), int(st.Gid)
	if toContainer != nil {
		pair := idtools.IDPair{
			UID: uid,
			GID: gid,
		}
		mappedUID, mappedGID, err := toContainer.ToContainer(pair)
		if err != nil {
			if (uid != 0) || (gid != 0) {
				return fmt.Errorf("mapping host ID pair %#v for %q to container: %w", pair, path, err)
			}
			mappedUID, mappedGID = uid, gid
		}
		uid, gid = mappedUID, mappedGID
	}
	if toHost != nil {
		pair := idtools.IDPair{
			UID: uid,
			GID: gid,
		}
		mappedPair, err := toHost.ToHostOverflow(pair)
		if err != nil {
			return fmt.Errorf("mapping container ID pair %#v for %q to host: %w", pair, path, err)
		}
		uid, gid = mappedPair.UID, mappedPair.GID
	}
	if uid != int(st.Uid) || gid != int(st.Gid) {
		capXattr, err := system.Lgetxattr(path, "security.capability")
		if err != nil && !errors.Is(err, system.ENOTSUP) && !errors.Is(err, system.EOVERFLOW) && err != system.ErrNotSupportedPlatform {
			return fmt.Errorf("%s: %w", os.Args[0], err)
		}

		// Make the change.
		if err := system.Lchown(path, uid, gid); err != nil {
			return fmt.Errorf("%s: %w", os.Args[0], err)
		}
		// Restore the SUID and SGID bits if they were originally set.
		if (info.Mode()&os.ModeSymlink == 0) && info.Mode()&(os.ModeSetuid|os.ModeSetgid) != 0 {
			if err := system.Chmod(path, info.Mode()); err != nil {
				return fmt.Errorf("%s: %w", os.Args[0], err)
			}
		}
		if capXattr != nil {
			if err := system.Lsetxattr(path, "security.capability", capXattr, 0); err != nil {
				return fmt.Errorf("%s: %w", os.Args[0], err)
			}
		}
		if isHardLink {
			c.inodes[i] = hardlinkTarget{path: path, uid: uid, gid: gid}
		}
	}
	return nil
}

// The caller holds the mutex. Save the mtime before the first unlink in
// each directory, even if the subsequent link fails.
func (c *platformChowner) relink(oldTarget, path string) error {
	parent := filepath.Dir(path)
	mtime, saved := c.parentMtimes[parent]
	if !saved {
		info, err := os.Stat(parent)
		if err != nil {
			return err
		}
		mtime = info.ModTime()
	}

	if err := os.Remove(path); err != nil {
		return err
	}
	if !saved {
		if c.parentMtimes == nil {
			c.parentMtimes = make(map[string]time.Time)
		}
		c.parentMtimes[parent] = mtime
	}
	return os.Link(oldTarget, path)
}

// Call after all walk workers have stopped, including on walk failure.
func (c *platformChowner) restoreParentMtimes() error {
	var errs []error
	for path, mtime := range c.parentMtimes {
		if err := os.Chtimes(path, time.Time{}, mtime); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
