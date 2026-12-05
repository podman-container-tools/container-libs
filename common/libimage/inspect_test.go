//go:build !remote

package libimage

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.podman.io/common/pkg/config"
	"go.podman.io/image/v5/manifest"
)

func TestInspectOCIHealthcheck(t *testing.T) {
	runtime := testNewRuntime(t)
	ctx := context.Background()

	images, err := runtime.Pull(
		ctx,
		"dir:testdata/oci-healthcheck",
		config.PullPolicyAlways,
		&PullOptions{},
	)

	require.NoError(t, err)
	require.Len(t, images, 1)

	data, err := images[0].Inspect(ctx, nil)
	require.NoError(t, err)

	expected := &manifest.Schema2HealthConfig{
		Test:          []string{"CMD-SHELL", "true"},
		Interval:      30 * time.Second,
		Timeout:       5 * time.Second,
		StartPeriod:   10 * time.Second,
		StartInterval: 2 * time.Second,
		Retries:       3,
	}
	require.Equal(t, expected, data.HealthCheck)
}
