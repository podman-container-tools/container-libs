package storage

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	digest "github.com/opencontainers/go-digest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// recomputeDigests counts only Digest and "manifest"-prefixed big data.
func createTestImageWithDigests(t *testing.T, store Store, id string, names []string, digests []digest.Digest) *Image {
	t.Helper()
	require.NotEmpty(t, digests)
	options := &ImageOptions{Digest: digests[0]}
	for i, d := range digests[1:] {
		options.BigData = append(options.BigData, ImageBigDataOption{
			Key:    fmt.Sprintf("manifest-%d", i),
			Data:   []byte(d.String()),
			Digest: d,
		})
	}
	img, err := store.CreateImage(id, names, "", "", options)
	require.NoError(t, err)
	require.ElementsMatch(t, digests, img.Digests)
	return img
}

func TestAddImageNameWithDigests(t *testing.T) {
	root := t.TempDir()
	opts := StoreOptions{RunRoot: filepath.Join(root, "run"), GraphRoot: filepath.Join(root, "root")}
	store := newTestStore(t, opts)

	d1 := digest.FromString("d1")
	d2 := digest.FromString("d2")
	img := createTestImageWithDigests(t, store, "image1", nil, []digest.Digest{d1, d2})

	callerDigests := []digest.Digest{d1, d2}
	require.NoError(t, store.AddImageNameWithDigests(img.ID, "repo:tag", callerDigests))

	got, err := store.Image(img.ID)
	require.NoError(t, err)
	assert.Contains(t, got.Names, "repo:tag")
	assert.Equal(t, []digest.Digest{d1, d2}, got.NameDigests["repo:tag"])

	// The JSON key is the on-disk format.
	imagesJSON, err := os.ReadFile(filepath.Join(store.GraphRoot(), "vfs-images", "images.json"))
	require.NoError(t, err)
	assert.Contains(t, string(imagesJSON), `"name-digests"`)

	callerDigests[0] = digest.FromString("mutated")
	got, err = store.Image(img.ID)
	require.NoError(t, err)
	assert.Equal(t, []digest.Digest{d1, d2}, got.NameDigests["repo:tag"])

	got.NameDigests["repo:tag"][0] = digest.FromString("mutated-again")
	got, err = store.Image(img.ID)
	require.NoError(t, err)
	assert.Equal(t, []digest.Digest{d1, d2}, got.NameDigests["repo:tag"])

	_, err = store.Shutdown(false)
	require.NoError(t, err)
	reopened := newTestStore(t, opts)
	got, err = reopened.Image(img.ID)
	require.NoError(t, err)
	assert.Equal(t, []digest.Digest{d1, d2}, got.NameDigests["repo:tag"])
}

func TestAddImageNameWithDigestsReplacesOnSameImage(t *testing.T) {
	store := newTestStore(t, StoreOptions{})
	d1 := digest.FromString("d1")
	d2 := digest.FromString("d2")
	img := createTestImageWithDigests(t, store, "image1", nil, []digest.Digest{d1, d2})

	require.NoError(t, store.AddImageNameWithDigests(img.ID, "repo:tag", []digest.Digest{d1, d2}))
	require.NoError(t, store.AddImageNameWithDigests(img.ID, "repo:tag", []digest.Digest{d2}))

	got, err := store.Image(img.ID)
	require.NoError(t, err)
	assert.Equal(t, []digest.Digest{d2}, got.NameDigests["repo:tag"])
}

func TestAddImageNameWithDigestsValidation(t *testing.T) {
	store := newTestStore(t, StoreOptions{})
	d1 := digest.FromString("d1")
	dOther := digest.FromString("other")
	img := createTestImageWithDigests(t, store, "image1", []string{"repo:tag"}, []digest.Digest{d1})

	err := store.AddImageNameWithDigests(img.ID, "repo:tag2", []digest.Digest{dOther})
	require.ErrorIs(t, err, ErrDigestUnknown)

	err = store.AddImageNameWithDigests(img.ID, "repo:tag2", nil)
	require.Error(t, err)

	for _, name := range []string{"", "UPPERCASE:tag", "repo:tag@sha256:short"} {
		err = store.AddImageNameWithDigests(img.ID, name, []digest.Digest{d1})
		require.ErrorContains(t, err, "parsing name", name)
	}

	got, err := store.Image(img.ID)
	require.NoError(t, err)
	assert.Equal(t, []string{"repo:tag"}, got.Names)
	assert.Empty(t, got.NameDigests)

	_, err = store.Image("repo:tag2")
	require.Error(t, err)
}

func TestAddImageNameWithDigestsMovesNameAndKeepsOldRecord(t *testing.T) {
	store := newTestStore(t, StoreOptions{})
	d1 := digest.FromString("d1")
	d2 := digest.FromString("d2")
	imgA := createTestImageWithDigests(t, store, "imageA", nil, []digest.Digest{d1})
	imgB := createTestImageWithDigests(t, store, "imageB", nil, []digest.Digest{d2})

	require.NoError(t, store.AddImageNameWithDigests(imgA.ID, "repo:latest", []digest.Digest{d1}))

	before, err := store.Image("repo:latest")
	require.NoError(t, err)
	assert.Equal(t, imgA.ID, before.ID)

	require.NoError(t, store.AddImageNameWithDigests(imgB.ID, "repo:latest", []digest.Digest{d2}))

	gotA, err := store.Image(imgA.ID)
	require.NoError(t, err)
	assert.NotContains(t, gotA.Names, "repo:latest")
	assert.Equal(t, []digest.Digest{d1}, gotA.NameDigests["repo:latest"])

	gotB, err := store.Image(imgB.ID)
	require.NoError(t, err)
	assert.Contains(t, gotB.Names, "repo:latest")
	assert.Equal(t, []digest.Digest{d2}, gotB.NameDigests["repo:latest"])

	resolved, err := store.Image("repo:latest")
	require.NoError(t, err)
	assert.Equal(t, imgB.ID, resolved.ID)
}

func TestAddNamesKeepsRecordOfReturningName(t *testing.T) {
	store := newTestStore(t, StoreOptions{})
	d1 := digest.FromString("d1")
	imgA := createTestImageWithDigests(t, store, "imageA", nil, []digest.Digest{d1})
	imgB := createTestImageWithDigests(t, store, "imageB", nil, []digest.Digest{d1})

	require.NoError(t, store.AddImageNameWithDigests(imgA.ID, "repo:tag", []digest.Digest{d1}))
	require.NoError(t, store.AddNames(imgB.ID, []string{"repo:tag"}))
	require.NoError(t, store.AddNames(imgA.ID, []string{"repo:other"}))
	require.NoError(t, store.AddNames(imgA.ID, []string{"repo:tag"}))

	got, err := store.Image(imgA.ID)
	require.NoError(t, err)
	assert.Equal(t, []string{"repo:tag", "repo:other"}, got.Names)
	assert.Equal(t, []digest.Digest{d1}, got.NameDigests["repo:tag"])

	got, err = store.Image(imgB.ID)
	require.NoError(t, err)
	assert.Empty(t, got.NameDigests)
}

func TestRemoveNamesAndSetNamesKeepRecords(t *testing.T) {
	store := newTestStore(t, StoreOptions{})
	d1 := digest.FromString("d1")
	img := createTestImageWithDigests(t, store, "image1", nil, []digest.Digest{d1})
	for _, name := range []string{"repo:a", "repo:b", "repo:c"} {
		require.NoError(t, store.AddImageNameWithDigests(img.ID, name, []digest.Digest{d1}))
	}

	require.NoError(t, store.RemoveNames(img.ID, []string{"repo:a"}))
	require.NoError(t, store.SetNames(img.ID, []string{"repo:c"}))

	got, err := store.Image(img.ID)
	require.NoError(t, err)
	assert.Equal(t, []string{"repo:c"}, got.Names)
	assert.Equal(t, map[string][]digest.Digest{"repo:a": {d1}, "repo:b": {d1}, "repo:c": {d1}}, got.NameDigests)
}

func TestAddImageNameWithDigestsRestoresRecordOnSaveError(t *testing.T) {
	store := newTestStore(t, StoreOptions{})
	d1 := digest.FromString("d1")
	d2 := digest.FromString("d2")
	img := createTestImageWithDigests(t, store, "image1", nil, []digest.Digest{d1, d2})
	require.NoError(t, store.AddImageNameWithDigests(img.ID, "repo:a", []digest.Digest{d1}))

	// A directory at the path of images.json makes the save fail.
	imagesJSON := filepath.Join(store.GraphRoot(), "vfs-images", "images.json")
	require.NoError(t, os.Remove(imagesJSON))
	require.NoError(t, os.Mkdir(imagesJSON, 0o700))
	require.Error(t, store.AddImageNameWithDigests(img.ID, "repo:a", []digest.Digest{d2}))
	require.Error(t, store.AddImageNameWithDigests(img.ID, "repo:b", []digest.Digest{d2}))

	got, err := store.Image(img.ID)
	require.NoError(t, err)
	assert.Equal(t, map[string][]digest.Digest{"repo:a": {d1}}, got.NameDigests)
}

func TestAddImageNameWithDigestsPullUp(t *testing.T) {
	roStore := newTestStore(t, StoreOptions{})
	d1 := digest.FromString("d1")
	img := createTestImageWithDigests(t, roStore, "image1", []string{"repo:a"}, []digest.Digest{d1})
	rwStore := newStoreOverReadOnlyCopy(t, roStore)

	require.NoError(t, rwStore.AddImageNameWithDigests(img.ID, "repo:b", []digest.Digest{d1}))

	got, err := rwStore.Image(img.ID)
	require.NoError(t, err)
	assert.Equal(t, []digest.Digest{d1}, got.NameDigests["repo:b"])
}

func TestAddNamesPullUpKeepsRecords(t *testing.T) {
	roStore := newTestStore(t, StoreOptions{})
	d1 := digest.FromString("d1")
	img := createTestImageWithDigests(t, roStore, "image1", []string{"repo:a"}, []digest.Digest{d1})
	require.NoError(t, roStore.AddImageNameWithDigests(img.ID, "repo:a", []digest.Digest{d1}))
	rwStore := newStoreOverReadOnlyCopy(t, roStore)

	require.NoError(t, rwStore.AddNames(img.ID, []string{"repo:c"}))

	got, err := rwStore.Image(img.ID)
	require.NoError(t, err)
	assert.Equal(t, []digest.Digest{d1}, got.NameDigests["repo:a"])
}

func TestCreateImagePullUpKeepsNameDigests(t *testing.T) {
	roStore := newTestStore(t, StoreOptions{})
	d1 := digest.FromString("d1")
	d2 := digest.FromString("d2")
	img := createTestImageWithDigests(t, roStore, "image1", []string{"repo:a"}, []digest.Digest{d1, d2})
	require.NoError(t, roStore.AddImageNameWithDigests(img.ID, "repo:a", []digest.Digest{d1}))
	require.NoError(t, roStore.AddImageNameWithDigests(img.ID, "repo:b", []digest.Digest{d2}))
	rwStore := newStoreOverReadOnlyCopy(t, roStore)

	_, err := rwStore.CreateImage(img.ID, nil, "", "", &ImageOptions{Digest: d1})
	require.NoError(t, err)

	got, err := rwStore.Image(img.ID)
	require.NoError(t, err)
	assert.Equal(t, []digest.Digest{d1}, got.NameDigests["repo:a"])
	assert.Equal(t, []digest.Digest{d2}, got.NameDigests["repo:b"])
}

func TestCreateImagePullUpKeepsRecordOfMovedName(t *testing.T) {
	roStore := newTestStore(t, StoreOptions{})
	d1 := digest.FromString("d1")
	d2 := digest.FromString("d2")
	img := createTestImageWithDigests(t, roStore, "image1", nil, []digest.Digest{d1})
	require.NoError(t, roStore.AddImageNameWithDigests(img.ID, "repo:old", []digest.Digest{d1}))
	other := createTestImageWithDigests(t, roStore, "image2", nil, []digest.Digest{d2})
	require.NoError(t, roStore.AddNames(other.ID, []string{"repo:old"}))
	rwStore := newStoreOverReadOnlyCopy(t, roStore)

	got, err := rwStore.CreateImage(img.ID, []string{"repo:old"}, "", "", nil)
	require.NoError(t, err)
	assert.Equal(t, map[string][]digest.Digest{"repo:old": {d1}}, got.NameDigests)
}

func TestCreateImagePullUpMovesNameFromWritableImage(t *testing.T) {
	roStore := newTestStore(t, StoreOptions{})
	d1 := digest.FromString("d1")
	d2 := digest.FromString("d2")
	roImg := createTestImageWithDigests(t, roStore, "image1", []string{"repo:a"}, []digest.Digest{d1})
	require.NoError(t, roStore.AddImageNameWithDigests(roImg.ID, "repo:a", []digest.Digest{d1}))
	rwStore := newStoreOverReadOnlyCopy(t, roStore)

	rwImg := createTestImageWithDigests(t, rwStore, "image2", nil, []digest.Digest{d2})
	require.NoError(t, rwStore.AddImageNameWithDigests(rwImg.ID, "repo:a", []digest.Digest{d2}))

	_, err := rwStore.CreateImage(roImg.ID, nil, "", "", nil)
	require.NoError(t, err)
	got, err := rwStore.Image(roImg.ID)
	require.NoError(t, err)
	assert.Contains(t, got.Names, "repo:a")
	assert.Equal(t, []digest.Digest{d1}, got.NameDigests["repo:a"])

	moved, err := rwStore.Image(rwImg.ID)
	require.NoError(t, err)
	assert.NotContains(t, moved.Names, "repo:a")
	assert.Equal(t, []digest.Digest{d2}, moved.NameDigests["repo:a"])
}
