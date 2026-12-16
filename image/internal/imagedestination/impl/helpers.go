package impl

import (
	"fmt"

	"go.podman.io/image/v5/internal/digests"
	"go.podman.io/image/v5/internal/manifest"
	"go.podman.io/image/v5/internal/private"
	compressiontypes "go.podman.io/image/v5/pkg/compression/types"
	"go.podman.io/image/v5/types"
)

// ReasonWhyOriginalCandidateDoesNotMatchTryReusingBlobOptions returns "" if the original blob passed to TryReusingBlobWithOptions
// is acceptable based on opts, or a reason (perhaps suitable for debug logs) if it is not.
func ReasonWhyOriginalCandidateDoesNotMatchTryReusingBlobOptions(info types.BlobInfo, opts private.TryReusingBlobOptions) string {
	if !manifest.CandidateCompressionMatchesReuseConditions(manifest.ReuseConditions{
		PossibleManifestFormats: opts.PossibleManifestFormats,
		RequiredCompression:     opts.RequiredCompression,
	}, opts.OriginalCompression) {
		return fmt.Sprintf("compression %s does not match required %s or MIME types %#v",
			optionalCompressionName(opts.OriginalCompression), optionalCompressionName(opts.RequiredCompression), opts.PossibleManifestFormats)
	}

	digestAlgorithm, err := opts.Digests.Choose(digests.Situation{
		Preexisting:                 info.Digest,
		CannotChangeAlgorithmReason: opts.CannotChangeDigestReason,
	})
	if err != nil {
		// If options.Digests and options.CannotChangeDigestReason conflict, there is no valid digest algorithm.
		// TryReusingBlobWithOptions could return a hard error in this situation,
		// but it would be in a context of "trying to reuse a blob", and users focus the reuse aspect.
		// Instead, treat this as "no match", and let the error surface in a later upload attempt.
		return fmt.Sprintf("no digest algorithm is acceptable for reuse: %v", err)
	}
	if info.Digest.Algorithm() != digestAlgorithm {
		// Hypothetically, a transport could match a blob by info.Digest and provide a digest using a different
		// desired algorithm; but in that case the transport must return the other digest, using the desired
		// algorithm, i.e. the original candidate alone is not acceptable.
		//
		// (As a matter of policy, we will not accept cross-digest-algorithm matching anyway.)
		return fmt.Sprintf("source digest %s does not match preferred %s", info.Digest.Algorithm(), digestAlgorithm)
	}

	return ""
}

func optionalCompressionName(algo *compressiontypes.Algorithm) string {
	if algo != nil {
		return algo.Name()
	}
	return "nil"
}
