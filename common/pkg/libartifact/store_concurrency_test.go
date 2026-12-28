package libartifact

import (
	"context"
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	libartTypes "go.podman.io/common/pkg/libartifact/types"
)

// hookReader runs hook on the first Read. Add() reads its blobs with the store
// lock released, so the hook stands in for another process using the store then.
type hookReader struct {
	io.Reader
	hook func()
}

func (h *hookReader) Read(p []byte) (int, error) {
	if h.hook != nil {
		h.hook()
		h.hook = nil
	}
	return h.Reader.Read(p)
}

func addString(ctx context.Context, t *testing.T, as *ArtifactStore, name, content string, hook func()) error {
	t.Helper()
	ref, err := NewArtifactReference(name)
	require.NoError(t, err)
	blob := libartTypes.ArtifactBlob{BlobReader: &hookReader{Reader: strings.NewReader(content), hook: hook}, FileName: "f"}
	_, err = as.Add(ctx, ref, []libartTypes.ArtifactBlob{blob}, &libartTypes.AddOptions{})
	return err
}

func names(ctx context.Context, t *testing.T, as *ArtifactStore) []string {
	t.Helper()
	list, err := as.List(ctx)
	require.NoError(t, err)
	out := []string{}
	for _, a := range list {
		out = append(out, a.Name)
	}
	return out
}

func remove(ctx context.Context, t *testing.T, as *ArtifactStore, name string) {
	t.Helper()
	ref, err := NewArtifactStorageReference(name)
	require.NoError(t, err)
	_, err = as.Remove(ctx, ref)
	require.NoError(t, err)
}

func TestArtifactStore_AddDoesNotUndoConcurrentRemove(t *testing.T) {
	as, ctx := setupTestStore(t)
	require.NoError(t, addString(ctx, t, as, "quay.io/test/old:v1", "old", nil))

	require.NoError(t, addString(ctx, t, as, "quay.io/test/new:v1", "new", func() {
		remove(ctx, t, as, "quay.io/test/old:v1")
	}))

	assert.Equal(t, []string{"quay.io/test/new:v1"}, names(ctx, t, as))
}

func TestArtifactStore_AddKeepsConcurrentAdd(t *testing.T) {
	as, ctx := setupTestStore(t)

	require.NoError(t, addString(ctx, t, as, "quay.io/test/first:v1", "first", func() {
		require.NoError(t, addString(ctx, t, as, "quay.io/test/second:v1", "second", nil))
	}))

	assert.ElementsMatch(t, []string{"quay.io/test/first:v1", "quay.io/test/second:v1"}, names(ctx, t, as))
}

func TestArtifactStore_AddSameNameConcurrently(t *testing.T) {
	as, ctx := setupTestStore(t)

	err := addString(ctx, t, as, "quay.io/test/same:v1", "one", func() {
		require.NoError(t, addString(ctx, t, as, "quay.io/test/same:v1", "two", nil))
	})

	assert.ErrorIs(t, err, libartTypes.ErrArtifactAlreadyExists)
	assert.Equal(t, []string{"quay.io/test/same:v1"}, names(ctx, t, as))
}

// Identical content is one blob on disk. Removing its only other user while it
// is being added deletes it, and the new artifact must not point at nothing.
func TestArtifactStore_AddFailsIfSharedBlobIsRemoved(t *testing.T) {
	as, ctx := setupTestStore(t)
	require.NoError(t, addString(ctx, t, as, "quay.io/test/old:v1", "shared", nil))

	// Remove the other user after the shared blob has been written, while a second one is copied.
	ref, err := NewArtifactReference("quay.io/test/new:v1")
	require.NoError(t, err)
	blobs := []libartTypes.ArtifactBlob{
		{BlobReader: strings.NewReader("shared"), FileName: "a"},
		{BlobReader: &hookReader{Reader: strings.NewReader("other"), hook: func() { remove(ctx, t, as, "quay.io/test/old:v1") }}, FileName: "b"},
	}
	_, err = as.Add(ctx, ref, blobs, &libartTypes.AddOptions{})

	require.ErrorContains(t, err, "removed while the artifact was being added")
	assert.Empty(t, names(ctx, t, as))
}
