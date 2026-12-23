//go:build !remote

package libimage

import (
	"testing"

	"github.com/stretchr/testify/require"
	"go.podman.io/image/v5/types"
)

func TestNewCopierRegistryToken(t *testing.T) {
	for _, tt := range []struct {
		name  string
		token string
		want  string
	}{
		{"token is passed on to the system context", "tok", "tok"},
		{"no token leaves the system context unset", "", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			copier, err := NewCopier(&CopyOptions{
				RegistryToken:       tt.token,
				SignaturePolicyPath: "../tests/policy.json",
			}, &types.SystemContext{})
			require.NoError(t, err)
			t.Cleanup(func() { _ = copier.Close() })

			require.Equal(t, tt.want, copier.systemContext.DockerBearerRegistryToken)
		})
	}
}
