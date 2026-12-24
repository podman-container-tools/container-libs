//go:build !remote

package libimage

import (
	"archive/tar"
	"bytes"
	"context"
	"os"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"testing"

	digest "github.com/opencontainers/go-digest"
	ociv1 "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/stretchr/testify/require"
	"go.podman.io/common/pkg/config"
	"go.podman.io/storage"
)

// FreedSize must report the space a removal actually releases.  Size counts
// every layer of an image including the shared ones, so summing it over a
// removal claims more than the images ever occupied.
// See https://github.com/podman-container-tools/podman/issues/27592.
func TestRemoveImagesReportedSize(t *testing.T) {
	runtime := testNewRuntime(t)
	ctx := context.Background()
	testCreateSharedLayerImages(t, ctx, runtime)

	_, totalSize, err := runtime.DiskUsage(ctx)
	require.NoError(t, err)
	require.Positive(t, totalSize)

	rmReports, rmErrors := runtime.RemoveImages(ctx, nil, &RemoveImagesOptions{WithSize: true})
	require.Nil(t, rmErrors)
	require.Len(t, rmReports, 2)

	var freed, size int64
	for _, report := range rmReports {
		require.True(t, report.Removed)
		require.GreaterOrEqual(t, report.FreedSize, int64(0))
		freed += report.FreedSize
		size += report.Size
	}

	// Both images are gone, so the space they occupied is released; the layer
	// they share must not be counted twice.
	require.Equal(t, totalSize, freed)

	// Size still reports the full size of each image, so it double counts the
	// shared layer.  That is what FreedSize exists to avoid.
	require.Greater(t, size, freed)
}

// A dry run must report the same FreedSize as the real run when the removed
// images share a layer.  The dry run leaves every image in the store, so each
// removal still sees the other image holding the shared layer.
func TestRemoveImagesDryRunSharedLayerSize(t *testing.T) {
	runtime := testNewRuntime(t)
	ctx := context.Background()
	ids := testCreateSharedLayerImages(t, ctx, runtime)

	_, totalSize, err := runtime.DiskUsage(ctx)
	require.NoError(t, err)
	require.Positive(t, totalSize)

	// Explicit IDs keep the report order the same in both runs.
	rmReports, rmErrors := testRemoveImagesDryRun(t, ctx, runtime, ids, &RemoveImagesOptions{WithSize: true})
	require.Nil(t, rmErrors)
	require.Len(t, rmReports, 2)

	// Guards against both runs being equally wrong, which the helper cannot see.
	var freed int64
	for _, report := range rmReports {
		freed += report.FreedSize
	}
	require.Equal(t, totalSize, freed)
}

// A dry run must report the same FreedSize as the real run when removing an
// image prunes its dangling parent.  The dry run leaves the child in the
// store, so its layer still sits on top of the parent's layer.
func TestRemoveImagesDryRunParentChainSize(t *testing.T) {
	runtime := testNewRuntime(t)
	ctx := context.Background()
	parent, child := testCreateParentAndChildImages(t, ctx, runtime)

	_, totalSize, err := runtime.DiskUsage(ctx)
	require.NoError(t, err)
	require.Positive(t, totalSize)

	rmReports, rmErrors := testRemoveImagesDryRun(t, ctx, runtime, []string{child.ID()}, &RemoveImagesOptions{WithSize: true})
	require.Nil(t, rmErrors)
	require.Len(t, rmReports, 2)
	require.Equal(t, child.ID(), rmReports[0].ID)
	require.Equal(t, parent.ID(), rmReports[1].ID, "the dangling parent must be pruned")

	// Guards against both runs being equally wrong, which the helper cannot see.
	var freed int64
	for _, report := range rmReports {
		require.True(t, report.Removed)
		freed += report.FreedSize
	}
	require.Equal(t, totalSize, freed)
}

// A dry run must match the real run when an image that keeps a child is
// reached twice.  The real run deletes the image on the first visit, while
// Removed stays false because of the child, so the second visit no longer
// finds it; the dry run still does.
func TestRemoveImagesDryRunRevisitImageWithChildren(t *testing.T) {
	runtime := testNewRuntime(t)
	ctx := context.Background()
	parent, _ := testCreateParentAndChildImages(t, ctx, runtime)

	rmReports, rmErrors := testRemoveImagesDryRun(t, ctx, runtime, []string{parent.ID(), parent.ID()}, &RemoveImagesOptions{WithSize: true})
	require.Nil(t, rmErrors)
	require.Len(t, rmReports, 1)
	// The second visit must not overwrite what the first one reported.
	require.False(t, rmReports[0].Removed, "the parent still has a child")
	require.Positive(t, rmReports[0].FreedSize, "deleting the parent frees its big data")
}

// A dry run must not prune a parent that keeps another child.  The dry run
// leaves the removed child in the store, so the parent check must only count
// the children a real run would leave.
func TestRemoveImagesDryRunParentWithRemainingChild(t *testing.T) {
	runtime := testNewRuntime(t)
	ctx := context.Background()
	parent, child := testCreateParentAndChildImages(t, ctx, runtime)
	sibling := testCreateChildImage(t, ctx, runtime, "sibling")
	require.NotEqual(t, child.ID(), sibling.ID())
	siblingParent, err := sibling.Parent(ctx)
	require.NoError(t, err)
	require.NotNil(t, siblingParent)
	require.Equal(t, parent.ID(), siblingParent.ID())

	rmReports, rmErrors := testRemoveImagesDryRun(t, ctx, runtime, []string{child.ID()}, nil)
	require.Nil(t, rmErrors)
	require.Len(t, rmReports, 1, "the parent still has a child and must not be pruned")
	require.Equal(t, child.ID(), rmReports[0].ID)

	// Guards against both runs being equally wrong, which the helper cannot see.
	imageState, _ := testStorageState(t, ctx, runtime)
	require.Contains(t, imageState, parent.ID())
	require.Contains(t, imageState, sibling.ID())
}

// A dry run must prune a dangling parent whose manifest list it removed
// earlier in the same call.  The dry run leaves the list in the store, so the
// parent check must not count the lists a real run would have deleted.
func TestRemoveImagesDryRunParentInRemovedManifestList(t *testing.T) {
	const listName = "localhost/dry-run-list:latest"
	runtime := testNewRuntime(t)
	ctx := context.Background()
	parent, child := testCreateParentAndChildImages(t, ctx, runtime)

	list, err := runtime.CreateManifestList(listName)
	require.NoError(t, err)
	instanceDigest, err := list.Add(ctx, parent.ID(), nil)
	require.NoError(t, err)
	// isDangling finds the parent in the list by this digest.
	require.Equal(t, parent.Digest(), instanceDigest)

	// The parent is the list's instance for this platform, so looking the
	// list up by name would resolve to the parent.  Another architecture
	// makes the name resolve to the list itself.
	otherArch := "arm64"
	if goruntime.GOARCH == otherArch {
		otherArch = "amd64"
	}
	require.NoError(t, list.AnnotateInstance(instanceDigest, &ManifestListAnnotateOptions{Architecture: otherArch}))

	// The list comes first, so it is gone when removing the child checks
	// whether the parent is dangling.
	rmReports, rmErrors := testRemoveImagesDryRun(t, ctx, runtime, []string{listName, child.ID()}, nil)
	require.Nil(t, rmErrors)
	require.Len(t, rmReports, 3)
	require.Equal(t, list.ID(), rmReports[0].ID)
	require.Equal(t, child.ID(), rmReports[1].ID)
	require.Equal(t, parent.ID(), rmReports[2].ID, "the parent is in no remaining list and must be pruned")
}

// A forced dry run must report the same FreedSize as the real run when a
// container uses the image.  The real run removes the container first, so the
// dry run must treat it as removed instead of failing on it.
func TestRemoveImagesDryRunForceContainerSize(t *testing.T) {
	runtime := testNewRuntime(t)
	ctx := context.Background()
	parent, child := testCreateParentAndChildImages(t, ctx, runtime)

	_, totalSize, err := runtime.DiskUsage(ctx)
	require.NoError(t, err)
	require.Positive(t, totalSize)

	_, err = runtime.store.CreateContainer("", nil, child.ID(), "", "", nil)
	require.NoError(t, err)

	rmReports, rmErrors := testRemoveImagesDryRun(t, ctx, runtime, []string{child.ID()}, &RemoveImagesOptions{Force: true, WithSize: true})
	require.Nil(t, rmErrors)
	require.Len(t, rmReports, 2)
	require.Equal(t, child.ID(), rmReports[0].ID)
	require.Equal(t, parent.ID(), rmReports[1].ID, "the dangling parent must be pruned")

	var freed int64
	for _, report := range rmReports {
		require.True(t, report.Removed)
		freed += report.FreedSize
	}
	require.Equal(t, totalSize, freed)
}

// testParentImageDir holds the image testCreateParentAndChildImages uses as
// the parent.
const testParentImageDir = "testdata/scratch-dir-5pec!@L"

// testCreateParentAndChildImages pulls an image and a child of it: an image
// with one more layer on top of the parent's layer, and the parent's history
// plus one entry, which is what makes libimage treat them as parent and
// child.  The parent is untagged, so removing the child prunes it.
func testCreateParentAndChildImages(t *testing.T, ctx context.Context, runtime *Runtime) (parent, child *Image) {
	pulledImages, err := runtime.Pull(ctx, "dir:"+testParentImageDir, config.PullPolicyAlways, &PullOptions{})
	require.NoError(t, err)
	require.Len(t, pulledImages, 1)
	parent = pulledImages[0]

	child = testCreateChildImage(t, ctx, runtime, "child")

	for _, name := range slices.Clone(parent.Names()) {
		require.NoError(t, parent.Untag(name))
	}

	// Make sure the fixture is what the tests rely on.
	childParent, err := child.Parent(ctx)
	require.NoError(t, err)
	require.NotNil(t, childParent)
	require.Equal(t, parent.ID(), childParent.ID())

	return parent, child
}

// testCreateChildImage creates a child of the image in testParentImageDir,
// which must already be in the store: the parent's layers plus one layer
// holding a file called name, and the parent's history plus one entry.
// Different names give different children of the same parent.
func testCreateChildImage(t *testing.T, ctx context.Context, runtime *Runtime, name string) *Image {
	// The child's own layer, a tar holding one file.
	var layer bytes.Buffer
	tw := tar.NewWriter(&layer)
	content := []byte(name)
	require.NoError(t, tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(content))}))
	_, err := tw.Write(content)
	require.NoError(t, err)
	require.NoError(t, tw.Close())
	layerDigest := digest.FromBytes(layer.Bytes())

	// The child's config and manifest are the parent's, plus that layer.
	readParentFile := func(file string) []byte {
		data, err := os.ReadFile(filepath.Join(testParentImageDir, file))
		require.NoError(t, err)
		return data
	}
	var manifest ociv1.Manifest
	require.NoError(t, json.Unmarshal(readParentFile("manifest.json"), &manifest))
	var imageConfig ociv1.Image
	require.NoError(t, json.Unmarshal(readParentFile(manifest.Config.Digest.Encoded()), &imageConfig))
	parentLayer := manifest.Layers[0].Digest.Encoded()

	imageConfig.RootFS.DiffIDs = append(imageConfig.RootFS.DiffIDs, layerDigest)
	imageConfig.History = append(imageConfig.History, ociv1.History{CreatedBy: name})
	configBytes, err := json.Marshal(imageConfig)
	require.NoError(t, err)
	manifest.Config.Digest = digest.FromBytes(configBytes)
	manifest.Config.Size = int64(len(configBytes))
	manifest.Layers = append(manifest.Layers, ociv1.Descriptor{
		MediaType: ociv1.MediaTypeImageLayer,
		Digest:    layerDigest,
		Size:      int64(layer.Len()),
	})
	manifestBytes, err := json.Marshal(manifest)
	require.NoError(t, err)

	childDir := t.TempDir()
	for file, data := range map[string][]byte{
		"version":                        readParentFile("version"),
		"manifest.json":                  manifestBytes,
		manifest.Config.Digest.Encoded(): configBytes,
		parentLayer:                      readParentFile(parentLayer),
		layerDigest.Encoded():            layer.Bytes(),
	} {
		require.NoError(t, os.WriteFile(filepath.Join(childDir, file), data, 0o644))
	}

	pulledImages, err := runtime.Pull(ctx, "dir:"+childDir, config.PullPolicyAlways, &PullOptions{})
	require.NoError(t, err)
	require.Len(t, pulledImages, 1)
	return pulledImages[0]
}

// testCreateSharedLayerImages pulls an image and creates a second image on
// top of the *same* layer, so both images share all of their layer data.  It
// returns the IDs of both images.
func testCreateSharedLayerImages(t *testing.T, ctx context.Context, runtime *Runtime) []string {
	pulledImages, err := runtime.Pull(ctx, "dir:testdata/scratch-dir-5pec!@L", config.PullPolicyAlways, &PullOptions{})
	require.NoError(t, err)
	require.Len(t, pulledImages, 1)

	src, err := pulledImages[0].storageReference.NewImageSource(ctx, &runtime.systemContext)
	require.NoError(t, err)
	defer src.Close()
	manifest, _, err := src.GetManifest(ctx, nil)
	require.NoError(t, err)

	shared, err := runtime.store.CreateImage("", []string{"localhost/shared:latest"},
		pulledImages[0].storageImage.TopLayer, "", &storage.ImageOptions{
			BigData: []storage.ImageBigDataOption{{
				Key:    storage.ImageDigestBigDataKey,
				Data:   manifest,
				Digest: pulledImages[0].storageImage.Digest,
			}},
		})
	require.NoError(t, err)

	return []string{pulledImages[0].ID(), shared.ID}
}
