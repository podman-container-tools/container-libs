package impl

import (
	"fmt"

	"go.podman.io/image/v5/internal/manifest"
	"go.podman.io/image/v5/internal/private"
	compressiontypes "go.podman.io/image/v5/pkg/compression/types"
)

// ReasonWhyOriginalCandidateDoesNotMatchTryReusingBlobOptions returns "" if the original blob passed to TryReusingBlobWithOptions
// is acceptable based on opts, or a reason (perhaps suitable for debug logs) if it is not.
func ReasonWhyOriginalCandidateDoesNotMatchTryReusingBlobOptions(opts private.TryReusingBlobOptions) string {
	if !manifest.CandidateCompressionMatchesReuseConditions(manifest.ReuseConditions{
		PossibleManifestFormats: opts.PossibleManifestFormats,
		RequiredCompression:     opts.RequiredCompression,
	}, opts.OriginalCompression) {
		return fmt.Sprintf("compression %s does not match required %s or MIME types %#v",
			optionalCompressionName(opts.OriginalCompression), optionalCompressionName(opts.RequiredCompression), opts.PossibleManifestFormats)
	}
	return ""
}

func optionalCompressionName(algo *compressiontypes.Algorithm) string {
	if algo != nil {
		return algo.Name()
	}
	return "nil"
}
