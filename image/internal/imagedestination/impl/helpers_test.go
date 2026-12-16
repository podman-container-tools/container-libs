package impl

import (
	"testing"

	"github.com/opencontainers/go-digest"
	imgspecv1 "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.podman.io/image/v5/internal/digests"
	"go.podman.io/image/v5/internal/manifest"
	"go.podman.io/image/v5/internal/private"
	"go.podman.io/image/v5/pkg/compression"
	"go.podman.io/image/v5/types"
)

func TestReasonWhyOriginalCandidateDoesNotMatchTryReusingBlobOptions(t *testing.T) {
	sha256blob := types.BlobInfo{
		Digest: digest.Digest("sha256:1234567890abcdef1234567890abcdef1234567890abcdef1234567890abcdef"),
	}
	sha512blob := types.BlobInfo{
		Digest: digest.Digest("sha512:1234567890abcdef1234567890abcdef1234567890abcdef1234567890abcdef1234567890abcdef1234567890abcdef1234567890abcdef1234567890abcdef"),
	}

	// RequiredCompression and PossibleManifestFormats are tested more in
	// CandidateCompressionMatchesReuseConditions
	for _, c := range []private.TryReusingBlobOptions{
		{ // PossibleManifestFormats
			Digests:                 digests.CanonicalDefault(),
			PossibleManifestFormats: []string{manifest.DockerV2Schema2MediaType},
			OriginalCompression:     &compression.Zstd,
		},
		{ // RequiredCompression
			Digests:             digests.CanonicalDefault(),
			RequiredCompression: &compression.Zstd,
			OriginalCompression: &compression.Gzip,
		},
	} {
		res := ReasonWhyOriginalCandidateDoesNotMatchTryReusingBlobOptions(sha256blob, c)
		assert.NotEqual(t, "", res)
	}
	res := ReasonWhyOriginalCandidateDoesNotMatchTryReusingBlobOptions(sha256blob, private.TryReusingBlobOptions{
		Digests:                 digests.CanonicalDefault(),
		PossibleManifestFormats: []string{imgspecv1.MediaTypeImageManifest},
		RequiredCompression:     &compression.Zstd,
		OriginalCompression:     &compression.Zstd,
	})
	assert.Equal(t, "", res)

	mustUse := func(algo digest.Algorithm) digests.Options {
		opts, err := digests.MustUse(algo)
		require.NoError(t, err)
		return opts
	}
	prefer := func(algo digest.Algorithm) digests.Options {
		opts, err := digests.CanonicalDefault().WithPreferred(algo)
		require.NoError(t, err)
		return opts
	}
	def := func(algo digest.Algorithm) digests.Options {
		opts, err := digests.CanonicalDefault().WithDefault(algo)
		require.NoError(t, err)
		return opts
	}
	for _, c := range []struct {
		opts           private.TryReusingBlobOptions
		sha256, sha512 bool
	}{
		{ // Default
			opts: private.TryReusingBlobOptions{
				Digests:                  digests.CanonicalDefault(),
				CannotChangeDigestReason: "",
			},
			sha256: true,
			sha512: true,
		},
		{ // CannotChangeDigestReason
			opts: private.TryReusingBlobOptions{
				Digests:                  digests.CanonicalDefault(),
				CannotChangeDigestReason: "test reason",
			},
			sha256: true,
			sha512: true,
		},
		{ // MustUse
			opts: private.TryReusingBlobOptions{
				Digests:                  mustUse(digest.SHA256),
				CannotChangeDigestReason: "",
			},
			sha256: true,
			sha512: false,
		},
		{ // MustUse + CannotChangeDigestReason
			opts: private.TryReusingBlobOptions{
				Digests:                  mustUse(digest.SHA256),
				CannotChangeDigestReason: "test reason",
			},
			sha256: true,
			sha512: false,
		},
		{ // Preferred
			opts: private.TryReusingBlobOptions{
				Digests:                  prefer(digest.SHA256),
				CannotChangeDigestReason: "",
			},
			sha256: true,
			sha512: false,
		},
		{ // Preferred + CannotChangeDigestReason
			opts: private.TryReusingBlobOptions{
				Digests:                  prefer(digest.SHA256),
				CannotChangeDigestReason: "test reason",
			},
			sha256: true,
			sha512: true,
		},
		{ // Default
			opts: private.TryReusingBlobOptions{
				Digests:                  def(digest.SHA256),
				CannotChangeDigestReason: "",
			},
			sha256: true,
			sha512: true,
		},
		{ // Default + CannotChangeDigestReason
			opts: private.TryReusingBlobOptions{
				Digests:                  def(digest.SHA256),
				CannotChangeDigestReason: "test reason",
			},
			sha256: true,
			sha512: true,
		},
	} {
		res := ReasonWhyOriginalCandidateDoesNotMatchTryReusingBlobOptions(sha256blob, c.opts)
		if c.sha256 {
			assert.Equal(t, "", res)
		} else {
			assert.NotEqual(t, "", res)
		}
		res = ReasonWhyOriginalCandidateDoesNotMatchTryReusingBlobOptions(sha512blob, c.opts)
		if c.sha512 {
			assert.Equal(t, "", res)
		} else {
			assert.NotEqual(t, "", res)
		}
	}
}
