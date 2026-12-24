package storage

import (
	"archive/tar"
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	digest "github.com/opencontainers/go-digest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.podman.io/storage/pkg/archive"
	"go.podman.io/storage/pkg/idtools"
	"go.podman.io/storage/pkg/reexec"
	"go.podman.io/storage/pkg/stringid"
)

func newTestStore(t *testing.T, testOptions StoreOptions) Store {
	wd := t.TempDir()

	options := testOptions
	if testOptions.RunRoot == "" {
		options.RunRoot = filepath.Join(wd, "run")
	}
	if testOptions.GraphRoot == "" {
		options.GraphRoot = filepath.Join(wd, "root")
	}
	if testOptions.GraphDriverName == "" {
		options.GraphDriverName = "vfs"
	}
	if testOptions.GraphDriverOptions == nil {
		options.GraphDriverOptions = []string{}
	}
	if len(testOptions.UIDMap) == 0 {
		options.UIDMap = []idtools.IDMap{{
			ContainerID: 0,
			HostID:      os.Getuid(),
			Size:        1,
		}}
	}
	if len(testOptions.GIDMap) == 0 {
		options.GIDMap = []idtools.IDMap{{
			ContainerID: 0,
			HostID:      os.Getgid(),
			Size:        1,
		}}
	}

	store, err := GetStore(options)
	require.NoError(t, err)
	return store
}

func TestStore(t *testing.T) {
	pullOpts := map[string]string{"Test1": "test1", "Test2": "test2"}
	store := newTestStore(t, StoreOptions{
		PullOptions: pullOpts,
	})

	root := store.RunRoot()
	require.NotNil(t, root)

	root = store.GraphRoot()
	require.NotNil(t, root)

	root = store.GraphDriverName()
	require.NotNil(t, root)

	gopts := store.GraphOptions()
	assert.Equal(t, []string{}, gopts)

	store.UIDMap()
	store.GIDMap()

	opts := store.PullOptions()
	assert.Equal(t, pullOpts, opts)

	_, err := store.GraphDriver()
	require.Nil(t, err)

	_, err = store.CreateLayer("foo", "bar", nil, "", false, nil)
	require.Error(t, err)

	_, _, err = store.PutLayer("foo", "bar", nil, "", true, nil, nil)
	require.Error(t, err)

	_, err = store.CreateImage("foo", nil, "bar", "", nil)
	require.Error(t, err)

	_, err = store.CreateContainer("foo", nil, "bar", "layer", "", nil)
	require.Error(t, err)

	_, err = store.Metadata("foobar")
	require.Error(t, err)

	err = store.SetMetadata("foo", "bar")
	require.Error(t, err)

	exists := store.Exists("foobar")
	require.False(t, exists)

	_, err = store.Status()
	require.Nil(t, err)

	err = store.Delete("foobar")
	require.Error(t, err)

	err = store.DeleteLayer("foobar")
	require.Error(t, err)

	_, err = store.DeleteImage("foobar", true)
	require.Error(t, err)

	_, err = store.DeleteImage("foobar", false)
	require.Error(t, err)

	err = store.DeleteContainer("foobar")
	require.Error(t, err)

	err = store.DeleteContainer("foobar")
	require.Error(t, err)

	err = store.Wipe()
	require.Nil(t, err)

	_, err = store.Mount("foobar", "")
	require.Error(t, err)

	_, err = store.Unmount("foobar", true)
	require.Error(t, err)

	_, err = store.Unmount("foobar", false)
	require.Error(t, err)

	_, err = store.Mounted("foobar")
	require.Error(t, err)

	_, err = store.Changes("foobar", "foobar")
	require.Error(t, err)

	_, err = store.DiffSize("foobar", "foobar")
	require.Error(t, err)

	_, err = store.Diff("foobar", "foobar", nil)
	require.Error(t, err)

	_, err = store.ApplyDiff("foobar", nil)
	require.Error(t, err)

	var d digest.Digest
	_, err = store.LayersByCompressedDigest(d)
	require.Error(t, err)

	_, err = store.LayersByUncompressedDigest(d)
	require.Error(t, err)

	_, err = store.LayerSize("foobar")
	require.Error(t, err)

	_, _, err = store.LayerParentOwners("foobar")
	require.Error(t, err)

	_, err = store.Layers()
	require.Nil(t, err)

	_, err = store.Images()
	require.Nil(t, err)

	_, err = store.Containers()
	require.Nil(t, err)

	_, err = store.Names("foobar")
	require.Error(t, err)

	err = store.SetNames("foobar", nil)
	require.Error(t, err)

	_, err = store.ListImageBigData("foobar")
	require.Error(t, err)

	_, err = store.ImageBigData("foo", "bar")
	require.Error(t, err)

	_, err = store.ImageBigDataSize("foo", "bar")
	require.Error(t, err)

	_, err = store.ImageBigDataDigest("foo", "bar")
	require.Error(t, err)

	err = store.SetImageBigData("foo", "bar", nil, nil)
	require.Error(t, err)

	_, err = store.ImageSize("foobar")
	require.Error(t, err)

	_, err = store.ListContainerBigData("foobar")
	require.Error(t, err)

	_, err = store.ContainerBigData("foo", "bar")
	require.Error(t, err)

	_, err = store.ContainerBigDataSize("foo", "bar")
	require.Error(t, err)

	_, err = store.ContainerBigDataDigest("foo", "bar")
	require.Error(t, err)

	err = store.SetContainerBigData("foo", "bar", nil)
	require.Error(t, err)

	_, err = store.ContainerSize("foobar")
	require.Error(t, err)

	_, err = store.Layer("foobar")
	require.Error(t, err)

	_, err = store.Image("foobar")
	require.Error(t, err)

	_, err = store.ImagesByTopLayer("foobar")
	require.Error(t, err)

	images, err := store.ImagesByDigest("foobar")
	require.NoError(t, err)
	assert.Equal(t, len(images), 0)

	_, err = store.Container("foobar")
	require.Error(t, err)

	_, err = store.ContainerByLayer("foobar")
	require.Error(t, err)

	_, err = store.ContainerDirectory("foobar")
	require.Error(t, err)

	err = store.SetContainerDirectoryFile("foo", "bar", nil)
	require.Error(t, err)

	_, err = store.FromContainerDirectory("foo", "bar")
	require.Error(t, err)

	_, err = store.ContainerRunDirectory("foobar")
	require.Error(t, err)

	err = store.SetContainerRunDirectoryFile("foo", "bar", nil)
	require.Error(t, err)

	_, err = store.FromContainerRunDirectory("foo", "bar")
	require.Error(t, err)

	_, _, err = store.ContainerParentOwners("foobar")
	require.Error(t, err)

	_, err = store.Lookup("foobar")
	require.Error(t, err)

	_, err = store.Shutdown(false)
	require.Nil(t, err)

	_, err = store.Shutdown(true)
	require.Nil(t, err)

	_, err = store.Version()
	require.Nil(t, err)

	// GetDigestLock returns digest-specific Locker.
	_, err = store.GetDigestLock(d)
	require.Error(t, err)

	store.Free()
	store.Free()
}

func TestWithSplitStore(t *testing.T) {
	wd := t.TempDir()

	pullOpts := map[string]string{"Test1": "test1", "Test2": "test2"}
	store := newTestStore(t, StoreOptions{
		ImageStore:  filepath.Join(wd, "imgstore"),
		PullOptions: pullOpts,
	})

	root := store.RunRoot()
	require.NotNil(t, root)

	root = store.GraphRoot()
	require.NotNil(t, root)

	root = store.GraphDriverName()
	require.NotNil(t, root)

	gopts := store.GraphOptions()
	assert.Equal(t, []string{}, gopts)

	store.UIDMap()
	store.GIDMap()

	opts := store.PullOptions()
	assert.Equal(t, pullOpts, opts)

	_, err := store.GraphDriver()
	require.Nil(t, err)

	_, err = store.CreateLayer("foo", "bar", nil, "", false, nil)
	require.Error(t, err)

	_, _, err = store.PutLayer("foo", "bar", nil, "", true, nil, nil)
	require.Error(t, err)

	_, err = store.CreateImage("foo", nil, "bar", "", nil)
	require.Error(t, err)

	_, err = store.CreateContainer("foo", nil, "bar", "layer", "", nil)
	require.Error(t, err)

	_, err = store.Metadata("foobar")
	require.Error(t, err)

	err = store.SetMetadata("foo", "bar")
	require.Error(t, err)

	exists := store.Exists("foobar")
	require.False(t, exists)

	_, err = store.Status()
	require.Nil(t, err)

	err = store.Delete("foobar")
	require.Error(t, err)

	err = store.DeleteLayer("foobar")
	require.Error(t, err)

	_, err = store.DeleteImage("foobar", true)
	require.Error(t, err)

	_, err = store.DeleteImage("foobar", false)
	require.Error(t, err)

	err = store.DeleteContainer("foobar")
	require.Error(t, err)

	err = store.DeleteContainer("foobar")
	require.Error(t, err)

	err = store.Wipe()
	require.Nil(t, err)

	_, err = store.Mount("foobar", "")
	require.Error(t, err)

	_, err = store.Unmount("foobar", true)
	require.Error(t, err)

	_, err = store.Unmount("foobar", false)
	require.Error(t, err)

	_, err = store.Mounted("foobar")
	require.Error(t, err)

	_, err = store.Changes("foobar", "foobar")
	require.Error(t, err)

	_, err = store.DiffSize("foobar", "foobar")
	require.Error(t, err)

	_, err = store.Diff("foobar", "foobar", nil)
	require.Error(t, err)

	_, err = store.ApplyDiff("foobar", nil)
	require.Error(t, err)

	var d digest.Digest
	_, err = store.LayersByCompressedDigest(d)
	require.Error(t, err)

	_, err = store.LayersByUncompressedDigest(d)
	require.Error(t, err)

	_, err = store.LayerSize("foobar")
	require.Error(t, err)

	_, _, err = store.LayerParentOwners("foobar")
	require.Error(t, err)

	_, err = store.Layers()
	require.Nil(t, err)

	_, err = store.Images()
	require.Nil(t, err)

	_, err = store.Containers()
	require.Nil(t, err)

	_, err = store.Names("foobar")
	require.Error(t, err)

	err = store.SetNames("foobar", nil)
	require.Error(t, err)

	_, err = store.ListImageBigData("foobar")
	require.Error(t, err)

	_, err = store.ImageBigData("foo", "bar")
	require.Error(t, err)

	_, err = store.ImageBigDataSize("foo", "bar")
	require.Error(t, err)

	_, err = store.ImageBigDataDigest("foo", "bar")
	require.Error(t, err)

	err = store.SetImageBigData("foo", "bar", nil, nil)
	require.Error(t, err)

	_, err = store.ImageSize("foobar")
	require.Error(t, err)

	_, err = store.ListContainerBigData("foobar")
	require.Error(t, err)

	_, err = store.ContainerBigData("foo", "bar")
	require.Error(t, err)

	_, err = store.ContainerBigDataSize("foo", "bar")
	require.Error(t, err)

	_, err = store.ContainerBigDataDigest("foo", "bar")
	require.Error(t, err)

	err = store.SetContainerBigData("foo", "bar", nil)
	require.Error(t, err)

	_, err = store.ContainerSize("foobar")
	require.Error(t, err)

	_, err = store.Layer("foobar")
	require.Error(t, err)

	_, err = store.Image("foobar")
	require.Error(t, err)

	_, err = store.ImagesByTopLayer("foobar")
	require.Error(t, err)

	images, err := store.ImagesByDigest("foobar")
	require.NoError(t, err)
	assert.Equal(t, len(images), 0)

	_, err = store.Container("foobar")
	require.Error(t, err)

	_, err = store.ContainerByLayer("foobar")
	require.Error(t, err)

	_, err = store.ContainerDirectory("foobar")
	require.Error(t, err)

	err = store.SetContainerDirectoryFile("foo", "bar", nil)
	require.Error(t, err)

	_, err = store.FromContainerDirectory("foo", "bar")
	require.Error(t, err)

	_, err = store.ContainerRunDirectory("foobar")
	require.Error(t, err)

	err = store.SetContainerRunDirectoryFile("foo", "bar", nil)
	require.Error(t, err)

	_, err = store.FromContainerRunDirectory("foo", "bar")
	require.Error(t, err)

	_, _, err = store.ContainerParentOwners("foobar")
	require.Error(t, err)

	_, err = store.Lookup("foobar")
	require.Error(t, err)

	_, err = store.Shutdown(false)
	require.Nil(t, err)

	_, err = store.Shutdown(true)
	require.Nil(t, err)

	_, err = store.Version()
	require.Nil(t, err)

	// GetDigestLock returns digest-specific Locker.
	_, err = store.GetDigestLock(d)
	require.Error(t, err)

	store.Free()
	store.Free()
}

func TestStoreMultiList(t *testing.T) {
	reexec.Init()

	store := newTestStore(t, StoreOptions{})

	_, err := store.CreateLayer("Layer", "", nil, "", false, nil)
	require.NoError(t, err)

	_, err = store.CreateImage("Image", nil, "Layer", "", nil)
	require.NoError(t, err)

	_, err = store.CreateContainer("Container", nil, "Image", "", "", nil)
	require.NoError(t, err)

	tests := []struct {
		options         MultiListOptions
		layerCounts     int
		imageCounts     int
		containerCounts int
	}{
		{
			options: MultiListOptions{
				Layers:     true,
				Images:     true,
				Containers: true,
			},
			layerCounts:     3,
			imageCounts:     1,
			containerCounts: 1,
		},

		{
			options: MultiListOptions{
				Layers:     true,
				Images:     false,
				Containers: false,
			},
			layerCounts:     3,
			imageCounts:     0,
			containerCounts: 0,
		},

		{
			options: MultiListOptions{
				Layers:     false,
				Images:     true,
				Containers: false,
			},
			layerCounts:     0,
			imageCounts:     1,
			containerCounts: 0,
		},

		{
			options: MultiListOptions{
				Layers:     false,
				Images:     false,
				Containers: true,
			},
			layerCounts:     0,
			imageCounts:     0,
			containerCounts: 1,
		},
	}

	for _, test := range tests {
		listResults, err := store.MultiList(test.options)
		require.NoError(t, err)
		require.Len(t, listResults.Layers, test.layerCounts)
		require.Len(t, listResults.Images, test.imageCounts)
		require.Len(t, listResults.Containers, test.containerCounts)
	}

	_, err = store.Shutdown(true)
	require.Nil(t, err)

	store.Free()
}

func TestStoreDelete(t *testing.T) {
	reexec.Init()

	store := newTestStore(t, StoreOptions{})

	options := MultiListOptions{
		Layers:     true,
		Images:     true,
		Containers: true,
	}

	expectedResult, err := store.MultiList(options)
	require.NoError(t, err)

	_, err = store.CreateLayer("LayerNoUsed", "", []string{"not-used"}, "", false, nil)
	require.NoError(t, err)

	_, err = store.CreateLayer("Layer", "", []string{"l1"}, "", false, nil)
	require.NoError(t, err)

	_, err = store.CreateImage("Image1", []string{"i1"}, "Layer", "", nil)
	require.NoError(t, err)

	_, err = store.CreateImage("Image", []string{"i"}, "Layer", "", nil)
	require.NoError(t, err)

	_, err = store.CreateContainer("Container", []string{"c"}, "Image", "", "", nil)
	require.NoError(t, err)

	_, err = store.CreateContainer("Container1", []string{"c1"}, "Image1", "", "", nil)
	require.NoError(t, err)

	err = store.DeleteContainer("Container")
	require.NoError(t, err)

	_, err = store.DeleteImage("Image", true)
	require.NoError(t, err)

	err = store.DeleteContainer("Container1")
	require.NoError(t, err)

	_, err = store.DeleteImage("Image1", true)
	require.NoError(t, err)

	err = store.DeleteLayer("LayerNoUsed")
	require.NoError(t, err)

	listResults, err := store.MultiList(options)
	require.NoError(t, err)

	require.Equal(t, expectedResult.Layers, listResults.Layers)
	require.Equal(t, expectedResult.Containers, listResults.Containers)
	require.Equal(t, expectedResult.Images, listResults.Images)

	_, err = store.Shutdown(true)
	require.Nil(t, err)

	store.Free()
}

func putTestLayer(t *testing.T, store Store) string {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	require.NoError(t, tw.WriteHeader(&tar.Header{Name: "file", Mode: 0o644, Size: 4, Typeflag: tar.TypeReg}))
	_, err := tw.Write([]byte("data"))
	require.NoError(t, err)
	require.NoError(t, tw.Close())
	layer, _, err := store.PutLayer("", "", nil, "", false, nil, &buf)
	require.NoError(t, err)
	return layer.ID
}

func openTestDiff(t *testing.T, store Store, layer string) io.ReadCloser {
	uncompressed := archive.Uncompressed
	diff, err := store.Diff("", layer, &DiffOptions{Compression: &uncompressed})
	require.NoError(t, err)
	return diff
}

// closeTestDiff drains before closing: Close races with the goroutine that assembles the stream.
func closeTestDiff(t *testing.T, diff io.ReadCloser) {
	_, err := io.Copy(io.Discard, diff)
	require.NoError(t, err)
	require.NoError(t, diff.Close())
}

// TestStoreDiffPinsLayer checks that an open Diff does not hold the store lock but keeps its layer from being deleted.
func TestStoreDiffPinsLayer(t *testing.T) {
	reexec.Init()

	for _, driver := range []string{"vfs", "overlay"} {
		t.Run(driver, func(t *testing.T) {
			if driver == "overlay" && os.Geteuid() != 0 {
				t.Skip("overlay needs root")
			}
			testStoreDiffPinsLayer(t, newTestStore(t, StoreOptions{GraphDriverName: driver}))
		})
	}
}

func testStoreDiffPinsLayer(t *testing.T, store Store) {
	t.Cleanup(func() { _, _ = store.Shutdown(true) })
	pinFile := func(id string) string {
		return filepath.Join(store.GraphRoot(), store.GraphDriverName()+"-layers", id+".pin.lock")
	}

	imageLayer, layer := putTestLayer(t, store), putTestLayer(t, store)
	diff := openTestDiff(t, store, imageLayer)
	contents, err := io.ReadAll(diff)
	require.NoError(t, err)
	require.NoError(t, diff.Close())
	img, err := store.CreateImage("", nil, imageLayer, "", nil)
	require.NoError(t, err)
	imageDiff := openTestDiff(t, store, imageLayer)

	created := make(chan error, 1)
	go func() {
		_, err := store.CreateLayer("", "", nil, "", false, nil)
		created <- err
	}()
	select {
	case err := <-created:
		require.NoError(t, err)
	case <-time.After(30 * time.Second):
		imageDiff.Close()
		t.Fatal("CreateLayer waited for the open Diff")
	}

	// A container's layer has no tar-split, so it is read under the store lock and gets no pin file.
	container, err := store.CreateLayer("", "", nil, "", false, nil)
	require.NoError(t, err)
	closeTestDiff(t, openTestDiff(t, store, container.ID))
	require.NoFileExists(t, pinFile(container.ID))

	_, err = store.DeleteImage(img.ID, true)
	require.ErrorIs(t, err, ErrLayerBeingRead)
	require.ErrorIs(t, store.Wipe(), ErrLayerBeingRead)
	_, err = store.Image(img.ID)
	require.NoError(t, err)
	layerDiff, secondLayerDiff := openTestDiff(t, store, layer), openTestDiff(t, store, layer)
	require.ErrorIs(t, store.DeleteLayer(layer), ErrLayerBeingRead)
	_, err = store.ApplyDiff(layer, bytes.NewReader(nil))
	require.ErrorIs(t, err, ErrLayerBeingRead)

	// GarbageCollect removes a pin whose layer is gone, and keeps the pins of existing layers.
	orphan := pinFile(stringid.GenerateRandomID())
	require.NoError(t, os.WriteFile(orphan, nil, 0o600))
	require.NoError(t, store.GarbageCollect())
	require.NoFileExists(t, orphan)
	require.FileExists(t, pinFile(layer))
	require.ErrorIs(t, store.DeleteLayer(layer), ErrLayerBeingRead)

	// Closing one reader twice does not drop the other reader's pin.
	closeTestDiff(t, layerDiff)
	_ = layerDiff.Close()
	require.ErrorIs(t, store.DeleteLayer(layer), ErrLayerBeingRead)
	closeTestDiff(t, secondLayerDiff)

	pinned, err := io.ReadAll(imageDiff)
	require.NoError(t, err)
	require.Equal(t, contents, pinned)
	require.NoError(t, imageDiff.Close())
	_, err = store.DeleteImage(img.ID, true)
	require.NoError(t, err)
	require.FileExists(t, pinFile(layer))
	require.NoError(t, store.DeleteLayer(layer))
	require.NoFileExists(t, pinFile(layer))

	// A diff the pin can't serve releases the pin and falls back to Diff under the store lock.
	from, to := putTestLayer(t, store), putTestLayer(t, store)
	uncompressed := archive.Uncompressed
	diff, err = store.Diff(from, to, &DiffOptions{Compression: &uncompressed})
	require.NoError(t, err)
	closeTestDiff(t, diff)
	require.NoError(t, store.DeleteLayer(to))

	// A pin that can't be taken falls back to Diff under the store lock, which streams the same bytes.
	unpinnable := putTestLayer(t, store)
	require.NoError(t, os.Mkdir(pinFile(unpinnable), 0o700))
	diff = openTestDiff(t, store, unpinnable)
	locked, err := io.ReadAll(diff)
	require.NoError(t, err)
	require.NoError(t, diff.Close())
	require.Equal(t, contents, locked)
	require.NoError(t, os.Remove(pinFile(unpinnable)))
	require.NoError(t, store.DeleteLayer(unpinnable))

	// A pin is kept in memory only while a reader holds it.
	layerPinFiles.mu.Lock()
	defer layerPinFiles.mu.Unlock()
	require.Empty(t, layerPinFiles.pins)
}

// TestStoreDiffPinsLayerAcrossProcesses checks the pin against a process with its own run root.
func TestStoreDiffPinsLayerAcrossProcesses(t *testing.T) {
	reexec.Init()

	if layer := os.Getenv("STORAGE_TEST_PINNED_LAYER"); layer != "" {
		store := newTestStore(t, StoreOptions{GraphRoot: os.Getenv("STORAGE_TEST_GRAPH_ROOT")})
		require.ErrorIs(t, store.DeleteLayer(layer), ErrLayerBeingRead)
		return
	}
	store := newTestStore(t, StoreOptions{})
	t.Cleanup(func() { _, _ = store.Shutdown(true) })
	layer := putTestLayer(t, store)
	// Closing one of two readers must keep the other's lock: the pin file is opened once per process.
	diff, closed := openTestDiff(t, store, layer), openTestDiff(t, store, layer)
	closeTestDiff(t, closed)

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestStoreDiffPinsLayerAcrossProcesses$", "-test.count=1")
	cmd.Env = append(os.Environ(), "STORAGE_TEST_PINNED_LAYER="+layer, "STORAGE_TEST_GRAPH_ROOT="+store.GraphRoot())
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))

	closeTestDiff(t, diff)
	require.NoError(t, store.DeleteLayer(layer))
}
