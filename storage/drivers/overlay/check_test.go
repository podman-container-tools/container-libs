//go:build linux

package overlay

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/moby/sys/mountinfo"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

func TestMountCheckOverlayIsVolatile(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("mounting an overlay needs root")
	}
	td := t.TempDir()
	for _, d := range []string{"lower", "upper", "work", "merged"} {
		require.NoError(t, os.Mkdir(filepath.Join(td, d), 0o755))
	}
	merged := filepath.Join(td, "merged")
	opts := fmt.Sprintf("lowerdir=%s,upperdir=%s,workdir=%s", filepath.Join(td, "lower"), filepath.Join(td, "upper"), filepath.Join(td, "work"))

	require.NoError(t, mountCheckOverlay(merged, 0, opts))
	t.Cleanup(func() { _ = unix.Unmount(merged, unix.MNT_DETACH) })

	mounts, err := mountinfo.GetMounts(mountinfo.SingleEntryFilter(merged))
	require.NoError(t, err)
	require.Len(t, mounts, 1)
	// Kernels from 6.4 report the option as fsync=volatile.
	opt := strings.Split(mounts[0].VFSOptions, ",")
	require.True(t, slices.Contains(opt, "volatile") || slices.Contains(opt, "fsync=volatile"), mounts[0].VFSOptions)
}
