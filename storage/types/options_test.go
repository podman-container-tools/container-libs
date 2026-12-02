package types

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.podman.io/storage/pkg/unshare"
)

func TestInvalidKeyFile(t *testing.T) {
	t.Setenv(storageConfEnv, "./storage_broken.conf")
	content := bytes.NewBufferString("")
	logrus.SetOutput(content)
	defer logrus.SetOutput(os.Stderr)
	logrus.SetLevel(logrus.DebugLevel)
	defer logrus.SetLevel(logrus.InfoLevel)
	var storageOpts StoreOptions
	storageOpts, err := LoadStoreOptions(LoadOptions{})
	require.NoError(t, err)
	assert.Equal(t, "/run/containers/test", storageOpts.RunRoot)

	assert.Contains(t, content.String(), "Failed to decode the keys [\\\"foo\\\" \\\"storage.options.graphroot\\\"] from \\\"./storage_broken.conf\\\"\"")
}

func TestLoadStoreOptions(t *testing.T) {
	t.Setenv(storageConfEnv, "./storage_test.conf")
	var storageOpts StoreOptions
	storageOpts, err := LoadStoreOptions(LoadOptions{})
	require.NoError(t, err)

	assert.Equal(t, "/run/"+strconv.Itoa(unshare.GetRootlessUID())+"/containers/storage", storageOpts.RunRoot)
	assert.Equal(t, os.Getenv("HOME")+"/"+strconv.Itoa(unshare.GetRootlessUID())+"/containers/storage", storageOpts.GraphRoot)
}

func loadStoreOptionsFromConf(t *testing.T, conf string) (StoreOptions, error) {
	t.Helper()

	path := filepath.Join(t.TempDir(), "storage.conf")
	require.NoError(t, os.WriteFile(path, []byte(conf), 0o600))
	t.Setenv(storageConfEnv, path)

	return LoadStoreOptions(LoadOptions{})
}

func TestLoadStoreOptionsImageStoreEnvExpansion(t *testing.T) {
	// expandEnvPath() resolves symlinks, so resolve the base directory up front
	// and expect the cleaned path for the not yet existing sub directories.
	baseDir, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	t.Setenv("CONTAINERS_TEST_STORAGE_DIR", baseDir)

	t.Run("imagestore", func(t *testing.T) {
		storageOpts, err := loadStoreOptionsFromConf(t, `[storage]
imagestore = "$CONTAINERS_TEST_STORAGE_DIR/images/$UID"
`)
		require.NoError(t, err)

		assert.Equal(t, filepath.Join(baseDir, "images", strconv.Itoa(unshare.GetRootlessUID())), storageOpts.ImageStore)
	})

	t.Run("imagestore equals graphroot", func(t *testing.T) {
		_, err := loadStoreOptionsFromConf(t, `[storage]
graphroot = "$CONTAINERS_TEST_STORAGE_DIR/storage"
imagestore = "$CONTAINERS_TEST_STORAGE_DIR/storage"
`)
		require.ErrorContains(t, err, "must either be not set or be different than graphroot")
	})
}
