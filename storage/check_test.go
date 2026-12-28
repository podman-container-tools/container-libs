package storage

import (
	"archive/tar"
	"fmt"
	"os"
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

func TestCheckDirectoryOpaqueWhiteoutWithContentInSameLayer(t *testing.T) {
	vectors := []struct {
		description string
		layers      [][]*tar.Header
		expected    []string
	}{
		{
			description: "opaque whiteout sorts after a subdirectory of the same layer",
			layers: [][]*tar.Header{
				{
					{Name: "d", Typeflag: tar.TypeDir, Mode: 0o755},
					{Name: "d/old", Typeflag: tar.TypeReg, Mode: 0o644},
				},
				{
					{Name: "d", Typeflag: tar.TypeDir, Mode: 0o755},
					{Name: "d/.a", Typeflag: tar.TypeDir, Mode: 0o755},
					{Name: "d/.a/f1", Typeflag: tar.TypeReg, Mode: 0o644},
					{Name: "d/.a/f2", Typeflag: tar.TypeReg, Mode: 0o644},
					{Name: "d/" + archive.WhiteoutOpaqueDir, Typeflag: tar.TypeReg, Mode: 0o644},
				},
			},
			expected: []string{"d/", "d/.a/", "d/.a/f1", "d/.a/f2"},
		},
		{
			description: "opaque whiteout next to an unrelated directory",
			layers: [][]*tar.Header{
				{
					{Name: "d", Typeflag: tar.TypeDir, Mode: 0o755},
					{Name: "d/old", Typeflag: tar.TypeDir, Mode: 0o755},
					{Name: "d/old/f", Typeflag: tar.TypeReg, Mode: 0o644},
					{Name: "d/f", Typeflag: tar.TypeReg, Mode: 0o644},
				},
				func() []*tar.Header {
					hdrs := []*tar.Header{{Name: "c", Typeflag: tar.TypeDir, Mode: 0o755}}
					for i := 1; i <= 9; i++ {
						hdrs = append(hdrs, &tar.Header{Name: fmt.Sprintf("c/%d", i), Typeflag: tar.TypeReg, Mode: 0o644})
					}
					hdrs = append(hdrs,
						&tar.Header{Name: "d", Typeflag: tar.TypeDir, Mode: 0o755},
						&tar.Header{Name: "d/" + archive.WhiteoutOpaqueDir, Typeflag: tar.TypeReg, Mode: 0o644},
						&tar.Header{Name: "d/.a", Typeflag: tar.TypeDir, Mode: 0o755},
					)
					for i := 1; i <= 30; i++ {
						hdrs = append(hdrs, &tar.Header{Name: fmt.Sprintf("d/.a/f%d", i), Typeflag: tar.TypeReg, Mode: 0o644})
					}
					return hdrs
				}(),
			},
			expected: func() []string {
				names := []string{"c/", "d/", "d/.a/"}
				for i := 1; i <= 9; i++ {
					names = append(names, fmt.Sprintf("c/%d", i))
				}
				for i := 1; i <= 30; i++ {
					names = append(names, fmt.Sprintf("d/.a/f%d", i))
				}
				return names
			}(),
		},
	}
	for i := range vectors {
		t.Run(vectors[i].description, func(t *testing.T) {
			cd := newCheckDirectoryDefaults()
			for _, layer := range vectors[i].layers {
				cd.headers(layer)
			}
			assert.ElementsMatch(t, vectors[i].expected, cd.names())
			d := cd.directory["d"]
			require.NotNil(t, d)
			assert.Equal(t, os.FileMode(0o755), d.mode)
		})
	}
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
