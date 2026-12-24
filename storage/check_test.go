package storage

import (
	"archive/tar"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.podman.io/storage/pkg/archive"
)

func TestCheckDirectory(t *testing.T) {
	vectors := []struct {
		description string
		headers     []tar.Header
		expected    []string
	}{
		{
			description: "basic",
			headers: []tar.Header{
				{Name: "a", Typeflag: tar.TypeDir},
			},
			expected: []string{
				"a/",
			},
		},
		{
			description: "whiteout",
			headers: []tar.Header{
				{Name: "a", Typeflag: tar.TypeDir},
				{Name: "a/b", Typeflag: tar.TypeDir},
				{Name: "a/b/c", Typeflag: tar.TypeReg},
				{Name: "a/b/d", Typeflag: tar.TypeReg},
				{Name: "a/b/" + archive.WhiteoutPrefix + "c", Typeflag: tar.TypeReg},
			},
			expected: []string{
				"a/",
				"a/b/",
				"a/b/d",
			},
		},
		{
			description: "opaque",
			headers: []tar.Header{
				{Name: "a", Typeflag: tar.TypeDir},
				{Name: "a/b", Typeflag: tar.TypeDir},
				{Name: "a/b/c", Typeflag: tar.TypeReg},
				{Name: "a/b/d", Typeflag: tar.TypeReg},
				{Name: "a/b/" + archive.WhiteoutOpaqueDir, Typeflag: tar.TypeReg},
			},
			expected: []string{
				"a/",
				"a/b/",
			},
		},
	}
	for i := range vectors {
		t.Run(vectors[i].description, func(t *testing.T) {
			cd := newCheckDirectoryDefaults()
			for _, hdr := range vectors[i].headers {
				cd.header(&hdr)
			}
			actual := cd.names()
			assert.ElementsMatch(t, vectors[i].expected, actual)
		})
	}
}

func TestCheckParentLayerInROStore(t *testing.T) {
	roStore := newTestStore(t, StoreOptions{})
	_, err := roStore.CreateLayer("ro-parent-layer", "", nil, "", false, nil)
	require.NoError(t, err)
	roStoreRoot := roStore.GraphRoot()
	_, err = roStore.Shutdown(false)
	require.NoError(t, err)

	// Copy the graph root to a fresh path so the global lock file cache
	// doesn't conflict (the first store registered these locks as RW).
	roStoreCopy := t.TempDir()
	require.NoError(t, os.CopyFS(roStoreCopy, os.DirFS(roStoreRoot)))

	rwStore := newTestStore(t, StoreOptions{
		GraphDriverOptions: []string{"imagestore=" + roStoreCopy},
	})
	t.Cleanup(func() { _, _ = rwStore.Shutdown(true) })

	_, err = rwStore.CreateLayer("rw-child-layer", "ro-parent-layer", nil, "", true, nil)
	require.NoError(t, err)

	report, err := rwStore.Check(nil)
	require.NoError(t, err)
	assert.Empty(t, report.Layers, "RW child layer with RO parent should not be flagged")
	assert.Empty(t, report.ROLayers, "RO parent layer should not be flagged")
}

func TestCheckDetectWriteable(t *testing.T) {
	var sawRWlayers, sawRWimages bool
	stoar, err := GetStore(StoreOptions{
		RunRoot:         t.TempDir(),
		GraphRoot:       t.TempDir(),
		GraphDriverName: "vfs",
	})
	require.NoError(t, err, "unexpected error initializing test store")
	s, ok := stoar.(*store)
	require.True(t, ok, "unexpected error making type assertion")
	_, done, err := readAllLayerStores(s, func(store roLayerStore) (struct{}, bool, error) {
		if roLayerStoreIsReallyReadWrite(store) { // implicitly checking that the type assertion in this function doesn't panic
			sawRWlayers = true
		}
		return struct{}{}, false, nil
	})
	assert.False(t, done, "unexpected error from readAllLayerStores")
	assert.NoError(t, err, "unexpected error from readAllLayerStores")
	assert.True(t, sawRWlayers, "unexpected error detecting which layer store is writeable")
	_, done, err = readAllImageStores(s, func(store roImageStore) (struct{}, bool, error) {
		if roImageStoreIsReallyReadWrite(store) { // implicitly checking that the type assertion in this function doesn't panic
			sawRWimages = true
		}
		return struct{}{}, false, nil
	})
	assert.False(t, done, "unexpected error from readAllImageStores")
	assert.NoError(t, err, "unexpected error from readAllImageStores")
	assert.True(t, sawRWimages, "unexpected error detecting which image store is writeable")
}

func TestImplicitDirectorySize(t *testing.T) {
	c := newCheckDirectoryDefaults()
	header := &tar.Header{Name: "etc/nested/payload", Typeflag: tar.TypeReg, Size: 7}
	c.headers([]*tar.Header{header})
	etc := c.directory["etc"]
	require.NotNil(t, etc)
	nested := etc.directory["nested"]
	require.NotNil(t, nested)
	assert.Zero(t, etc.size)
	assert.Zero(t, nested.size)
	payload, ok := nested.file["payload"]
	require.True(t, ok)
	assert.Equal(t, int64(7), payload.size)
}

func TestCompareFileInfoSymlinkPermissions(t *testing.T) {
	// Tar headers often record symlink modes other than 0777; on Linux the
	// on-disk mode from lstat is always 0777 because there is no lchmod.
	fromTar := checkFileInfo{typeflag: tar.TypeSymlink, mode: 0o555}
	fromDisk := checkFileInfo{typeflag: tar.TypeSymlink, mode: 0o777}

	diff := compareFileInfo(fromTar, fromDisk, nil, checkIgnore{})
	assert.Empty(t, diff, "symlink permission bits should not be treated as content modifications")

	// Regular files must still report permission differences.
	regA := checkFileInfo{typeflag: tar.TypeReg, mode: 0o644}
	regB := checkFileInfo{typeflag: tar.TypeReg, mode: 0o755}
	diff = compareFileInfo(regA, regB, nil, checkIgnore{})
	assert.Contains(t, diff, "mode:")
}

// TestCompareCheckDirectorySymlinkHeaderMode reproduces the podman system check
// false positive from issue #1416: a layer tar records a symlink with mode
// 0555, extraction leaves the on-disk symlink at 0777, and the check must not
// report the layer as modified.
func TestCompareCheckDirectorySymlinkHeaderMode(t *testing.T) {
	tmpDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "target"), []byte("hello\n"), 0o644))
	require.NoError(t, os.Symlink("target", filepath.Join(tmpDir, "link")))

	expected := newCheckDirectoryDefaults()
	expected.headers([]*tar.Header{
		{Name: "target", Typeflag: tar.TypeReg, Mode: 0o644, Size: 6},
		{Name: "link", Typeflag: tar.TypeSymlink, Linkname: "target", Mode: 0o555},
	})
	actual, err := newCheckDirectoryFromDirectory(tmpDir)
	require.NoError(t, err)

	// Ignore ownership/timestamps so the assertion focuses on symlink mode:
	// tar headers default to uid/gid 0 while the on-disk tree is owned by the test user.
	diffs := compareCheckDirectory(expected, actual, nil, checkIgnore{
		timestamps: true,
		ownership:  true,
	})
	for _, d := range diffs {
		assert.NotContains(t, d, "mode:", "unexpected mode difference in %q", d)
		assert.False(t, strings.Contains(d, "link") && strings.Contains(d, "mode"),
			"symlink header mode must not flag content modified: %s", d)
	}
	assert.Empty(t, diffs)
}
