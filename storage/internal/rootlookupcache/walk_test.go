package rootlookupcache

import (
	"io/fs"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWalkDir(t *testing.T) {
	tempDir := t.TempDir()
	root, err := os.OpenRoot(tempDir)
	require.NoError(t, err)
	defer root.Close()

	require.NoError(t, root.MkdirAll("a/nested", 0o700))
	require.NoError(t, root.MkdirAll("b/d", 0o700))
	for _, file := range []string{"a/file", "a/nested/c", "b/d/e"} {
		require.NoError(t, root.WriteFile(file, []byte(file), 0o600))
	}
	require.NoError(t, root.Symlink("../b", "a/inside"))
	require.NoError(t, root.Symlink("../outside", "escaping"))

	collectPaths := func(walk func(string, fs.WalkDirFunc) error, start string) ([]string, error) {
		var visited []string
		err := walk(start, func(path string, _ fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			visited = append(visited, path)

			return nil
		})

		return visited, err
	}

	cache := NewCache(root)
	defer func() {
		require.NoError(t, cache.Close())
	}()

	for _, c := range []struct {
		name  string
		start string
	}{
		{"root", "."},
		{"subdir", "a"},
		{"nested subdir", "a/nested"},
		{"file", "a/file"},
		{"symlink to a directory", "a/inside"},
		{"escaping symlink", "escaping"},
	} {
		t.Run(c.name, func(t *testing.T) {
			expected, expectedErr := collectPaths(func(start string, fn fs.WalkDirFunc) error {
				return fs.WalkDir(root.FS(), start, fn)
			}, c.start)
			actual, actualErr := collectPaths(cache.WalkDir, c.start)

			assert.Equal(t, expected, actual)
			if expectedErr == nil {
				require.NoError(t, actualErr)
			} else {
				require.Error(t, actualErr)
				assert.Equal(t, expectedErr.Error(), actualErr.Error())
			}
		})
	}
}
