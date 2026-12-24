//go:build !remote

package libimage

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.podman.io/common/pkg/config"
	"go.podman.io/image/v5/types"
)

func TestSave(t *testing.T) {
	runtime := testNewRuntime(t)
	ctx := context.Background()

	// Prefetch alpine, busybox.
	pullOptions := &PullOptions{}
	pullOptions.Writer = os.Stdout
	_, err := runtime.Pull(ctx, "quay.io/libpod/alpine:latest", config.PullPolicyAlways, pullOptions)
	require.NoError(t, err)
	_, err = runtime.Pull(ctx, "quay.io/libpod/busybox:latest", config.PullPolicyAlways, pullOptions)
	require.NoError(t, err)

	// Save the two images into a multi-image archive.  This way, we can
	// reload the images for each test.
	saveOptions := &SaveOptions{}
	saveOptions.Writer = os.Stdout
	dockerImageCache := filepath.Join(t.TempDir(), "savedockerimagecache")
	err = runtime.Save(ctx, []string{"alpine", "busybox"}, "docker-archive", dockerImageCache, saveOptions)
	require.NoError(t, err)

	saveOptions = &SaveOptions{}
	saveOptions.Writer = os.Stdout
	ociImageCache := filepath.Join(t.TempDir(), "saveociimagecache")
	err = runtime.Save(ctx, []string{"alpine", "busybox"}, "oci-archive", ociImageCache, saveOptions)
	require.NoError(t, err)

	loadOptions := &LoadOptions{}
	loadOptions.Writer = os.Stdout

	// The table tests are smoke tests to exercise the different code
	// paths.  More detailed tests follow below.
	for _, test := range []struct {
		names       []string
		tags        []string
		format      string
		isDir       bool
		expectError bool
	}{
		// No `names`
		{nil, nil, "", false, true},
		{[]string{}, nil, "", false, true},
		// Invalid/unsupported format
		{[]string{"something"}, nil, "", false, true},
		{[]string{"something"}, nil, "else", false, true},
		// oci
		{[]string{"busybox"}, nil, "oci-dir", true, false},
		{[]string{"busybox"}, nil, "oci-archive", false, false},
		{[]string{"busybox"}, []string{"localhost/tag:1", "quay.io/repo/image:tag"}, "oci-archive", false, false},
		// oci-archive now supports multi-image archives
		{[]string{"busybox", "alpine"}, nil, "oci-archive", false, false},
		// additional tags and multi-images conflict
		{[]string{"busybox", "alpine"}, []string{"tag"}, "oci-archive", false, true},
		// docker
		{[]string{"busybox"}, nil, "docker-archive", false, false},
		{[]string{"busybox"}, []string{"localhost/tag:1", "quay.io/repo/image:tag"}, "docker-archive", false, false},
		{[]string{"busybox"}, nil, "docker-dir", true, false},
		{[]string{"busybox", "alpine"}, nil, "docker-archive", false, false},
		// additional tags and multi-images conflict
		{[]string{"busybox", "alpine"}, []string{"tag"}, "docker-archive", false, true},
	} {
		// First clean up all images and load the cache.
		_, rmErrors := runtime.RemoveImages(ctx, nil, nil)
		require.Nil(t, rmErrors)
		if test.format == "oci-archive" {
			_, err = runtime.Load(ctx, ociImageCache, loadOptions)
			require.NoError(t, err)
		} else {
			_, err = runtime.Load(ctx, dockerImageCache, loadOptions)
			require.NoError(t, err)
		}

		tmp := t.TempDir()
		if !test.isDir {
			tmp += "/archive.tar"
		}

		saveOptions.AdditionalTags = test.tags
		err = runtime.Save(ctx, test.names, test.format, tmp, saveOptions)
		if test.expectError {
			require.Error(t, err, "%v", test)
			continue
		}
		require.NoError(t, err, "%v", test)

		// Now remove all images again and attempt to load the
		// previously saved ones.
		_, rmErrors = runtime.RemoveImages(ctx, nil, nil)
		require.Nil(t, rmErrors)

		namesAndTags := append(test.names, test.tags...) //nolint:gocritic // ignore "appendAssign: append result not assigned to the same slice"
		loadedImages, err := runtime.Load(ctx, tmp, loadOptions)
		require.NoError(t, err)
		require.Len(t, loadedImages, len(namesAndTags))

		// Now make sure that all specified names (and tags) resolve to
		// an image the local containers storage.  Note that names are
		// only preserved in archives.
		if strings.HasSuffix(test.format, "-dir") {
			continue
		}
		_, err = runtime.ListImagesByNames(namesAndTags)
		require.NoError(t, err, "%v", test)
	}
}

func TestSaveOCIArchiveByIDAndEvents(t *testing.T) {
	runtime := testNewRuntime(t)
	ctx := context.Background()

	eventCh := runtime.EventChannel()

	// Load two local test images from testdata (no network required).
	loaded, err := runtime.Load(ctx, "testdata/oci-two-images.tar.xz", nil)
	require.NoError(t, err)
	require.Equal(t, []string{"example.com/empty:latest", "example.com/empty/but:different"}, loaded)

	// Drain load events.
	for len(eventCh) > 0 {
		<-eventCh
	}

	// Save by image ID and verify the archive preserves the unnamed entry.
	img, _, err := runtime.LookupImage("example.com/empty:latest", nil)
	require.NoError(t, err)
	idArchive := filepath.Join(t.TempDir(), "by-id.tar")
	err = runtime.Save(ctx, []string{img.ID()}, "oci-archive", idArchive, nil)
	require.NoError(t, err)

	require.Len(t, eventCh, 1)
	ev := <-eventCh
	require.Equal(t, EventTypeImageSave, ev.Type)
	require.Equal(t, img.ID(), ev.ID)

	// Save multiple images and verify events and reload.
	multiArchive := filepath.Join(t.TempDir(), "multi.tar")
	err = runtime.Save(ctx, []string{"example.com/empty:latest", "example.com/empty/but:different"}, "oci-archive", multiArchive, nil)
	require.NoError(t, err)
	require.Len(t, eventCh, 2)
	for len(eventCh) > 0 {
		ev := <-eventCh
		require.Equal(t, EventTypeImageSave, ev.Type)
	}

	// Save one image with additional tags (multiple refs pointing to the same image).
	taggedArchive := filepath.Join(t.TempDir(), "multi-tag.tar")
	err = runtime.Save(ctx, []string{"example.com/empty:latest"}, "oci-archive", taggedArchive, &SaveOptions{
		AdditionalTags: []string{"localhost/ko-layout-smoke:latest", "localhost/ko-layout-smoke:stable"},
	})
	require.NoError(t, err)

	// Remove all images and reload the ID-saved archive: should load unnamed as sha256:<id>.
	_, rmErrors := runtime.RemoveImages(ctx, nil, &RemoveImagesOptions{Force: true})
	require.Empty(t, rmErrors)
	reloadedByID, err := runtime.Load(ctx, idArchive, nil)
	require.NoError(t, err)
	require.Equal(t, []string{"sha256:" + img.ID()}, reloadedByID)

	// Remove all and reload the multi-image archive.
	_, rmErrors = runtime.RemoveImages(ctx, nil, &RemoveImagesOptions{Force: true})
	require.Empty(t, rmErrors)
	reloadedMulti, err := runtime.Load(ctx, multiArchive, nil)
	require.NoError(t, err)
	require.Equal(t, []string{"example.com/empty:latest", "example.com/empty/but:different"}, reloadedMulti)

	// Remove all and reload the multi-tag archive.
	_, rmErrors = runtime.RemoveImages(ctx, nil, &RemoveImagesOptions{Force: true})
	require.Empty(t, rmErrors)
	reloadedTagged, err := runtime.Load(ctx, taggedArchive, nil)
	require.NoError(t, err)
	require.Equal(t, []string{"example.com/empty:latest", "localhost/ko-layout-smoke:latest", "localhost/ko-layout-smoke:stable"}, reloadedTagged)
}

func TestSaveOCIArchivePartialFailureDoesNotWrite(t *testing.T) {
	runtime := testNewRuntime(t)
	ctx := context.Background()

	loaded, err := runtime.Load(ctx, "testdata/oci-two-images.tar.xz", nil)
	require.NoError(t, err)
	require.Equal(t, []string{"example.com/empty:latest", "example.com/empty/but:different"}, loaded)

	injectedErr := errors.New("injected second image failure")
	newFailSecondOptions := func(calls *int) *SaveOptions {
		opts := &SaveOptions{}
		opts.DestinationLookupReferenceFunc = func(ref types.ImageReference) (types.ImageReference, error) {
			*calls++
			if *calls == 2 {
				return nil, injectedErr
			}
			return ref, nil
		}
		return opts
	}

	// Failure after the first image commits must not create a partial archive.
	missingArchive := filepath.Join(t.TempDir(), "partial.tar")
	calls := 0
	err = runtime.Save(ctx, []string{"example.com/empty:latest", "example.com/empty/but:different"}, "oci-archive", missingArchive, newFailSecondOptions(&calls))
	require.ErrorIs(t, err, injectedErr)
	require.Equal(t, 2, calls)
	_, statErr := os.Stat(missingArchive)
	require.ErrorIs(t, statErr, os.ErrNotExist)

	// Failure after the first image commits must not overwrite an existing file.
	existingArchive := filepath.Join(t.TempDir(), "existing.tar")
	originalContent := []byte("keep me intact")
	require.NoError(t, os.WriteFile(existingArchive, originalContent, 0o600))

	calls = 0
	err = runtime.Save(ctx, []string{"example.com/empty:latest", "example.com/empty/but:different"}, "oci-archive", existingArchive, newFailSecondOptions(&calls))
	require.ErrorIs(t, err, injectedErr)
	require.Equal(t, 2, calls)
	gotContent, err := os.ReadFile(existingArchive)
	require.NoError(t, err)
	require.Equal(t, originalContent, gotContent)
}
