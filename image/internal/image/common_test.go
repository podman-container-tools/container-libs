package image

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/opencontainers/go-digest"
	imgspecv1 "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.podman.io/image/v5/docker/reference"
	"go.podman.io/image/v5/internal/digests"
	"go.podman.io/image/v5/manifest"
	"go.podman.io/image/v5/pkg/compression"
	compressiontypes "go.podman.io/image/v5/pkg/compression/types"
	"go.podman.io/image/v5/types"
)

func TestCommonImageEditedImage(t *testing.T) {
	// A minimal test, most testing happens for the individual format’s editedImage methods.
	originalSrc := newOCI1ImageSource(t, "oci1-config.json", "httpd:latest")
	original := commonImage{manifestOCI1FromFixture(t, originalSrc, "oci1.json")}

	layerInfos := append(slices.Clone(original.LayerInfos()[1:]), original.LayerInfos()[0])
	res, err := original.EditedImage(context.Background(), EditedImageEdits{
		LayerInfos: layerInfos,
	}, EditedImageInfo{})
	require.NoError(t, err)
	manifestblob, mt, err := res.Manifest(context.Background())
	require.NoError(t, err)
	m, err := manifestInstanceFromBlob(context.Background(), nil, originalSrc, manifestblob, mt)
	require.NoError(t, err)
	assert.Equal(t, layerInfos, m.LayerInfos())

	_, err = original.EditedImage(context.Background(), EditedImageEdits{
		ManifestMIMEType: "an unknown MIME type",
	}, EditedImageInfo{
		Digests: digests.CanonicalDefault(),
	})
	assert.Error(t, err)
}

func TestCommonImageUpdatedImageNeedsLayerDiffIDs(t *testing.T) {
	// A minimal test, most testing happens for the individual format’s EditedImageNeedsLayerDiffIDs methods.
	m := commonImage{manifestSchema1FromComponentsLikeFixture(t)}
	for mt, expected := range map[string]bool{
		manifest.DockerV2Schema1SignedMediaType: false,
		manifest.DockerV2Schema2MediaType:       true,
	} {
		needsDiffIDs := m.UpdatedImageNeedsLayerDiffIDs(types.ManifestUpdateOptions{
			ManifestMIMEType: mt,
		})
		assert.Equal(t, expected, needsDiffIDs, mt)
	}
}

func TestCommonImageUpdatedImage(t *testing.T) {
	// A minimal test, most testing happens for the individual format’s editedImage methods.
	originalSrc := newOCI1ImageSource(t, "oci1-config.json", "httpd:latest")
	original := commonImage{manifestOCI1FromFixture(t, originalSrc, "oci1.json")}
	memoryDest := newMemoryImageDest(originalSrc.ref)
	memoryDestInfo := types.ManifestUpdateInformation{
		Destination: memoryDest,
	}

	layerInfos := append(slices.Clone(original.LayerInfos()[1:]), original.LayerInfos()[0])
	res, err := original.UpdatedImage(context.Background(), types.ManifestUpdateOptions{
		LayerInfos:      layerInfos,
		InformationOnly: memoryDestInfo,
	})
	require.NoError(t, err)
	assert.Equal(t, layerInfos, res.LayerInfos())

	_, err = original.UpdatedImage(context.Background(), types.ManifestUpdateOptions{
		ManifestMIMEType: "an unknown MIME type",
		InformationOnly:  memoryDestInfo,
	})
	assert.Error(t, err)
}

func TestEditedImageEditsFromManifestUpdateOptions(t *testing.T) {
	layerInfos := []types.BlobInfo{
		{
			Digest:               "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			Size:                 42,
			URLs:                 []string{"https://example.com/"},
			Annotations:          map[string]string{"a": "b"},
			MediaType:            "ignored",
			CompressionOperation: types.Compress,
			CompressionAlgorithm: &compression.Gzip,
			CryptoOperation:      types.Encrypt,
		},
		{
			Digest:               "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
			Size:                 42,
			URLs:                 []string{"https://example.com/"},
			Annotations:          map[string]string{"a": "b"},
			MediaType:            "ignored",
			CompressionOperation: types.Compress,
			CompressionAlgorithm: &compression.Gzip,
			CryptoOperation:      types.Encrypt,
		},
	}
	embeddedRef, err := reference.ParseNormalizedNamed("busybox:latest")
	require.NoError(t, err)
	res := editedImageEditsFromManifestUpdateOptions(&types.ManifestUpdateOptions{
		LayerInfos:              layerInfos,
		EmbeddedDockerReference: embeddedRef,
		ManifestMIMEType:        imgspecv1.MediaTypeImageManifest,
		InformationOnly:         types.ManifestUpdateInformation{},
	})
	assert.Equal(t, EditedImageEdits{
		LayerInfos:              layerInfos,
		EmbeddedDockerReference: embeddedRef,
		ManifestMIMEType:        imgspecv1.MediaTypeImageManifest,
	}, res)
}

// assertJSONEqualsFixture tests that jsonBytes is structurally equal to fixture,
// possibly ignoring ignoreFields
func assertJSONEqualsFixture(t *testing.T, jsonBytes []byte, fixture string, ignoreFields ...string) {
	var contents map[string]any
	err := json.Unmarshal(jsonBytes, &contents)
	require.NoError(t, err)

	fixtureBytes, err := os.ReadFile(filepath.Join("fixtures", fixture))
	require.NoError(t, err)
	var fixtureContents map[string]any

	err = json.Unmarshal(fixtureBytes, &fixtureContents)
	require.NoError(t, err)
	for _, f := range ignoreFields {
		delete(contents, f)
		delete(fixtureContents, f)
	}
	assert.Equal(t, fixtureContents, contents)
}

// layerInfosWithCryptoOperation returns a copy of input where CryptoOperation is set to op
func layerInfosWithCryptoOperation(input []types.BlobInfo, op types.LayerCrypto) []types.BlobInfo {
	res := slices.Clone(input)
	for i := range res {
		res[i].CryptoOperation = op
	}
	return res
}

// layerInfosWithCompressionEdits returns a copy of input where CompressionOperation and CompressionAlgorithm is set to op and algo
func layerInfosWithCompressionEdits(input []types.BlobInfo, op types.LayerCompression, algo *compressiontypes.Algorithm) []types.BlobInfo {
	res := slices.Clone(input)
	for i := range res {
		res[i].CompressionOperation = op
		res[i].CompressionAlgorithm = algo
	}
	return res
}

func digestsMustUse(t *testing.T, algo digest.Algorithm) digests.Options {
	opts, err := digests.MustUse(algo)
	require.NoError(t, err)
	return opts
}

func digestsPrefer(t *testing.T, algo digest.Algorithm) digests.Options {
	opts, err := digests.CanonicalDefault().WithPreferred(algo)
	require.NoError(t, err)
	return opts
}

func digestsDefault(t *testing.T, algo digest.Algorithm) digests.Options {
	opts, err := digests.CanonicalDefault().WithDefault(algo)
	require.NoError(t, err)
	return opts
}
