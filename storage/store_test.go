package storage

import (
	"archive/tar"
	"bytes"
	"os"
	"path/filepath"
	"testing"

	digest "github.com/opencontainers/go-digest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.podman.io/storage/pkg/idtools"
	"go.podman.io/storage/pkg/reexec"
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

// assertOnlyLayerMatches asserts that a layer lookup returned exactly one layer
// with the expected ID, and returns it for further assertions.
func assertOnlyLayerMatches(t *testing.T, layers []Layer, err error, expectedID string) Layer {
	t.Helper()
	require.NoError(t, err)
	require.Len(t, layers, 1)
	require.Equal(t, expectedID, layers[0].ID)
	return layers[0]
}

func TestLayerParentDigest(t *testing.T) {
	store := newTestStore(t, StoreOptions{})
	defer func() {
		_, _ = store.Shutdown(false)
	}()

	rootDiffID := digest.Canonical.FromString("root contents")
	root, _, err := store.PutLayer("", "", nil, "", false, &LayerOptions{UncompressedDigest: rootDiffID}, nil)
	require.NoError(t, err)

	layers, err := store.LayersByParentAndUncompressedDigest("", rootDiffID)
	layer := assertOnlyLayerMatches(t, layers, err, root.ID)
	assert.Equal(t, rootDiffID, layer.UncompressedDigest)

	childDiffID := digest.Canonical.FromString("child contents")
	child, _, err := store.PutLayer("", root.ID, nil, "", false, &LayerOptions{UncompressedDigest: childDiffID}, nil)
	require.NoError(t, err)

	// The same digest under a different parent is a separate record.
	otherParent, _, err := store.PutLayer("", "", nil, "", false, nil, nil)
	require.NoError(t, err)
	other, _, err := store.PutLayer("", otherParent.ID, nil, "", false, &LayerOptions{UncompressedDigest: childDiffID}, nil)
	require.NoError(t, err)

	layers, err = store.LayersByParentAndUncompressedDigest(root.ID, childDiffID)
	assertOnlyLayerMatches(t, layers, err, child.ID)

	layers, err = store.LayersByParentAndUncompressedDigest(otherParent.ID, childDiffID)
	assertOnlyLayerMatches(t, layers, err, other.ID)

	// TOC and uncompressed digests are distinct lookup keys.
	tocDigest := digest.Canonical.FromString("toc contents")
	tocLayer, _, err := store.PutLayer("", "", nil, "", false, &LayerOptions{TOCDigest: tocDigest}, nil)
	require.NoError(t, err)
	layers, err = store.LayersByParentAndTOCDigest("", tocDigest)
	assertOnlyLayerMatches(t, layers, err, tocLayer.ID)
	_, err = store.LayersByParentAndUncompressedDigest("", tocDigest)
	assert.ErrorIs(t, err, ErrLayerUnknown)

	// A layer created without a digest is not found.
	anonymous, _, err := store.PutLayer("", "", nil, "", false, nil, nil)
	require.NoError(t, err)
	_, err = store.LayersByParentAndUncompressedDigest("", digest.Canonical.FromString("missing"))
	assert.ErrorIs(t, err, ErrLayerUnknown)

	// A digest learned while applying a diff is indexed.
	makeTar := func(content string) []byte {
		var buf bytes.Buffer
		tw := tar.NewWriter(&buf)
		require.NoError(t, tw.WriteHeader(&tar.Header{Name: "file", Mode: 0o644, Size: int64(len(content))}))
		_, err := tw.Write([]byte(content))
		require.NoError(t, err)
		require.NoError(t, tw.Close())
		return buf.Bytes()
	}
	_, err = store.ApplyDiff(anonymous.ID, bytes.NewReader(makeTar("first")))
	require.NoError(t, err)
	updated, err := store.Layer(anonymous.ID)
	require.NoError(t, err)
	require.NotEmpty(t, updated.UncompressedDigest)
	layers, err = store.LayersByParentAndUncompressedDigest("", updated.UncompressedDigest)
	assertOnlyLayerMatches(t, layers, err, anonymous.ID)

	// A changed digest removes the old index entry and adds the new one.
	oldDigest := updated.UncompressedDigest
	_, err = store.ApplyDiff(anonymous.ID, bytes.NewReader(makeTar("second")))
	require.NoError(t, err)
	updated, err = store.Layer(anonymous.ID)
	require.NoError(t, err)
	require.NotEqual(t, oldDigest, updated.UncompressedDigest)
	_, err = store.LayersByParentAndUncompressedDigest("", oldDigest)
	assert.ErrorIs(t, err, ErrLayerUnknown)
	layers, err = store.LayersByParentAndUncompressedDigest("", updated.UncompressedDigest)
	assertOnlyLayerMatches(t, layers, err, anonymous.ID)

	// Deleting a record removes it from the index.
	require.NoError(t, store.DeleteLayer(child.ID))
	_, err = store.LayersByParentAndUncompressedDigest(root.ID, childDiffID)
	assert.ErrorIs(t, err, ErrLayerUnknown)

	// Reopen the store to exercise loading the indexes from layers.json.
	graphRoot, runRoot, driver := store.GraphRoot(), store.RunRoot(), store.GraphDriverName()
	uidMap, gidMap := store.UIDMap(), store.GIDMap()
	_, err = store.Shutdown(false)
	require.NoError(t, err)
	store, err = GetStore(StoreOptions{
		GraphRoot:          graphRoot,
		RunRoot:            runRoot,
		GraphDriverName:    driver,
		GraphDriverOptions: []string{},
		UIDMap:             uidMap,
		GIDMap:             gidMap,
	})
	require.NoError(t, err)

	layers, err = store.LayersByParentAndUncompressedDigest("", rootDiffID)
	assertOnlyLayerMatches(t, layers, err, root.ID)
}

func TestCreateImagePullUpByMatchingDigest(t *testing.T) {
	roRoot := t.TempDir()
	matchingDigest := digest.Canonical.FromString("image contents")
	legacyDigest := digest.Canonical.FromString("legacy image contents")
	legacyID := legacyDigest.Encoded()

	// Populate a read-only image store by hand.
	roImagesDir := filepath.Join(roRoot, "vfs-images")
	require.NoError(t, os.MkdirAll(roImagesDir, 0o700))
	roImages := []Image{
		{ID: "ro-image", MatchingDigest: matchingDigest, Names: []string{"ro-name"}},
		{ID: legacyID},
	}
	data, err := json.Marshal(&roImages)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(roImagesDir, "images.json"), data, 0o600))

	store := newTestStore(t, StoreOptions{
		GraphDriverOptions: []string{"vfs.imagestore=" + roRoot},
	})

	// The record is copied up under the existing ID, not under a random one.
	pulledUp, err := store.CreateImage("", nil, "", "", &ImageOptions{MatchingDigest: matchingDigest})
	require.NoError(t, err)
	require.Equal(t, "ro-image", pulledUp.ID)
	require.Equal(t, matchingDigest, pulledUp.MatchingDigest)
	stored, err := store.Image(pulledUp.ID)
	require.NoError(t, err)
	require.Contains(t, stored.Names, "ro-name")
	found, err := store.ImageByMatchingDigest(matchingDigest)
	require.NoError(t, err)
	require.Equal(t, "ro-image", found.ID)

	// Images created by older versions are found by their legacy ID, which is
	// the encoded matching digest.
	pulledUp, err = store.CreateImage("", nil, "", "", &ImageOptions{MatchingDigest: legacyDigest})
	require.NoError(t, err)
	require.Equal(t, legacyID, pulledUp.ID)
	require.Equal(t, legacyDigest, pulledUp.MatchingDigest)

	_, err = store.Shutdown(false)
	require.NoError(t, err)
	store.Free()
}
