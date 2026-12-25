//go:build !remote

package libimage

import (
	"archive/tar"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.podman.io/common/pkg/config"
	"go.podman.io/image/v5/transports"
	"go.podman.io/storage"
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
	imageCache := filepath.Join(t.TempDir(), "saveimagecache")
	err = runtime.Save(ctx, []string{"alpine", "busybox"}, "docker-archive", imageCache, saveOptions)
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
		// oci-archive doesn't support multi-image archives
		{[]string{"busybox", "alpine"}, nil, "oci-archive", false, true},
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
		_, err = runtime.Load(ctx, imageCache, loadOptions)
		require.NoError(t, err)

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

func importTestImageWithPlatform(t *testing.T, runtime *Runtime, tag, osName, arch, variant, content string) string {
	t.Helper()
	tarPath := filepath.Join(t.TempDir(), "layer.tar")
	f, err := os.Create(tarPath)
	require.NoError(t, err)
	tw := tar.NewWriter(f)
	require.NoError(t, tw.WriteHeader(&tar.Header{Name: "marker", Mode: 0o644, Size: int64(len(content))}))
	_, err = tw.Write([]byte(content))
	require.NoError(t, err)
	require.NoError(t, tw.Close())
	require.NoError(t, f.Close())

	id, err := runtime.Import(context.Background(), tarPath, &ImportOptions{
		CopyOptions: CopyOptions{Variant: variant},
		Tag:         tag,
		OS:          osName,
		Arch:        arch,
	})
	require.NoError(t, err)
	img, _, err := runtime.LookupImage(id, nil)
	require.NoError(t, err)
	ref, err := img.StorageReference()
	require.NoError(t, err)
	return transports.ImageName(ref)
}

func TestSavePlatform(t *testing.T) {
	runtime := testNewRuntime(t)
	ctx := context.Background()

	amd64Ref := importTestImageWithPlatform(t, runtime, "localhost/single-amd64:latest", "linux", "amd64", "", "amd64")
	arm64Ref := importTestImageWithPlatform(t, runtime, "localhost/single-arm64:latest", "linux", "arm64", "", "arm64")
	armV7Ref := importTestImageWithPlatform(t, runtime, "", "linux", "arm", "v7", "arm-v7")
	armV6Ref := importTestImageWithPlatform(t, runtime, "", "linux", "arm", "v6", "arm-v6")
	windowsRef := importTestImageWithPlatform(t, runtime, "", "windows", "amd64", "", "windows")
	importTestImageWithPlatform(t, runtime, "localhost/other-arm64:latest", "linux", "arm64", "", "arm64-2")

	list, err := runtime.CreateManifestList("localhost/mylist:latest")
	require.NoError(t, err)
	for _, ref := range []string{amd64Ref, arm64Ref, armV7Ref, armV6Ref, windowsRef} {
		_, err = list.Add(ctx, ref, &ManifestListAddOptions{})
		require.NoError(t, err)
	}

	assertLoadedPlatform := func(t *testing.T, archive, osName, arch, variant string) {
		t.Helper()
		verifyRuntime := testNewRuntime(t)
		loaded, err := verifyRuntime.Load(ctx, archive, &LoadOptions{})
		require.NoError(t, err)
		require.Equal(t, []string{"localhost/mylist:latest"}, loaded)
		img, _, err := verifyRuntime.LookupImage("localhost/mylist:latest", nil)
		require.NoError(t, err)
		info, err := img.inspectInfo(ctx)
		require.NoError(t, err)
		require.Equal(t, osName, info.Os)
		require.Equal(t, arch, info.Architecture)
		require.Equal(t, variant, info.Variant)
	}

	// Platform selection from a manifest list on both saveDockerArchive and saveSingleImage.
	for _, tc := range []struct {
		format, osName, arch, variant string
	}{
		{"docker-archive", "linux", "amd64", ""},
		{"docker-archive", "linux", "arm64", ""},
		{"docker-archive", "linux", "arm", "v7"},
		{"docker-archive", "linux", "arm", "v6"},
		{"docker-archive", "windows", "amd64", ""},
		{"oci-archive", "linux", "arm", "v7"},
		{"oci-archive", "windows", "amd64", ""},
	} {
		dest := filepath.Join(t.TempDir(), "archive.tar")
		saveOpts := &SaveOptions{CopyOptions: CopyOptions{OS: tc.osName, Architecture: tc.arch, Variant: tc.variant}}
		require.NoError(t, runtime.Save(ctx, []string{"localhost/mylist:latest"}, tc.format, dest, saveOpts), "%+v", tc)
		assertLoadedPlatform(t, dest, tc.osName, tc.arch, tc.variant)
	}

	// Multi-image docker-archive honors platform selection for every image.
	multiDest := filepath.Join(t.TempDir(), "multi.tar")
	multiNames := []string{"localhost/mylist:latest", "localhost/other-arm64:latest"}
	require.NoError(t, runtime.Save(ctx, multiNames, "docker-archive", multiDest, &SaveOptions{
		CopyOptions: CopyOptions{OS: "linux", Architecture: "arm64"},
	}))
	verifyRuntime := testNewRuntime(t)
	loaded, err := verifyRuntime.Load(ctx, multiDest, &LoadOptions{})
	require.NoError(t, err)
	require.ElementsMatch(t, multiNames, loaded)
	for _, name := range multiNames {
		img, _, err := verifyRuntime.LookupImage(name, nil)
		require.NoError(t, err)
		info, err := img.inspectInfo(ctx)
		require.NoError(t, err)
		require.Equal(t, "arm64", info.Architecture)
	}

	// Mismatched platform fails with ErrImageUnknown for both manifest lists and single images.
	for _, format := range []string{"docker-archive", "oci-archive"} {
		err = runtime.Save(ctx, []string{"localhost/mylist:latest"}, format, filepath.Join(t.TempDir(), "list.tar"), &SaveOptions{
			CopyOptions: CopyOptions{OS: "linux", Architecture: "s390x"},
		})
		require.ErrorIs(t, err, storage.ErrImageUnknown)

		err = runtime.Save(ctx, []string{"localhost/single-arm64:latest"}, format, filepath.Join(t.TempDir(), "single.tar"), &SaveOptions{
			CopyOptions: CopyOptions{OS: "linux", Architecture: "amd64"},
		})
		require.ErrorIs(t, err, storage.ErrImageUnknown)
	}

	// Saving single-platform images with no platform set remains unaffected on any host arch.
	for _, name := range []string{"localhost/single-amd64:latest", "localhost/single-arm64:latest"} {
		require.NoError(t, runtime.Save(ctx, []string{name}, "docker-archive", filepath.Join(t.TempDir(), "default.tar"), &SaveOptions{}))
	}
}
