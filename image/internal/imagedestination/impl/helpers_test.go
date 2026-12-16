package impl

import (
	"testing"

	imgspecv1 "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/stretchr/testify/assert"
	"go.podman.io/image/v5/internal/manifest"
	"go.podman.io/image/v5/internal/private"
	"go.podman.io/image/v5/pkg/compression"
)

func TestReasonWhyOriginalCandidateDoesNotMatchTryReusingBlobOptions(t *testing.T) {
	// RequiredCompression and PossibleManifestFormats are tested more in
	// CandidateCompressionMatchesReuseConditions
	for _, c := range []private.TryReusingBlobOptions{
		{ // PossibleManifestFormats
			PossibleManifestFormats: []string{manifest.DockerV2Schema2MediaType},
			OriginalCompression:     &compression.Zstd,
		},
		{ // RequiredCompression
			RequiredCompression: &compression.Zstd,
			OriginalCompression: &compression.Gzip,
		},
	} {
		res := ReasonWhyOriginalCandidateDoesNotMatchTryReusingBlobOptions(c)
		assert.NotEqual(t, "", res)
	}
	res := ReasonWhyOriginalCandidateDoesNotMatchTryReusingBlobOptions(private.TryReusingBlobOptions{
		PossibleManifestFormats: []string{imgspecv1.MediaTypeImageManifest},
		RequiredCompression:     &compression.Zstd,
		OriginalCompression:     &compression.Zstd,
	})
	assert.Equal(t, "", res)
}
