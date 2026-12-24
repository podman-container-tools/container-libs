package ssh

import (
	"context"
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"
	"go.podman.io/common/pkg/config"
)

func TestDialNetContext_CancelledContext(t *testing.T) {
	u, err := url.Parse("ssh://testhost/run/podman/podman.sock")
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err = DialNetContext(ctx, nil, "tcp", u)
	require.ErrorIs(t, err, context.Canceled)
}

func TestValidate(t *testing.T) {
	// Test adding ssh port
	dst, uri, err := Validate(nil, "ssh://testhost", 0, "")
	require.Nil(t, err)
	require.Equal(t, dst.URI, "ssh://testhost:22")
	require.Equal(t, dst.URI, uri.String())
	dst, _, err = Validate(nil, "ssh://testhost", 22022, "")
	require.Nil(t, err)
	require.Equal(t, dst.URI, "ssh://testhost:22022")

	// Test adding user
	dst, _, err = Validate(url.User("root"), "ssh://testhost", 0, "")
	require.Nil(t, err)
	require.Equal(t, dst.URI, "ssh://root@testhost:22")

	// Test adding identity
	dst, _, err = Validate(nil, "ssh://testhost", 0, "/path/to/sshkey")
	require.Nil(t, err)
	require.Equal(t, dst.Identity, "/path/to/sshkey")

	// Test that the URI path is preserved (#1551)
	dst, _, err = Validate(nil, "ssh://testhost/run/podman/podman.sock", 0, "")
	require.Nil(t, err)
	require.Equal(t, dst.URI, "ssh://testhost:22/run/podman/podman.sock")
	dst, _, err = Validate(nil, "ssh://testhost/var/run/podman/podman.sock", 0, "")
	require.Nil(t, err)
	require.Equal(t, dst.URI, "ssh://testhost:22/var/run/podman/podman.sock")
}

func TestAddConnectionToFarm(t *testing.T) {
	for _, tt := range []struct {
		name        string
		farms       map[string][]string
		farmDefault string
		farm        string
		connection  string
		wantFarms   map[string][]string
		wantDefault string
	}{
		{
			name:        "the first farm becomes the default",
			farms:       map[string][]string{},
			farm:        "farm1",
			connection:  "QA",
			wantFarms:   map[string][]string{"farm1": {"QA"}},
			wantDefault: "farm1",
		},
		{
			name:        "adding the same connection again keeps one entry",
			farms:       map[string][]string{"farm1": {"QA"}},
			farmDefault: "farm1",
			farm:        "farm1",
			connection:  "QA",
			wantFarms:   map[string][]string{"farm1": {"QA"}},
			wantDefault: "farm1",
		},
		{
			name:        "a second connection is appended",
			farms:       map[string][]string{"farm1": {"QA"}},
			farmDefault: "farm1",
			farm:        "farm1",
			connection:  "prod",
			wantFarms:   map[string][]string{"farm1": {"QA", "prod"}},
			wantDefault: "farm1",
		},
		{
			name:        "a second farm does not change the default",
			farms:       map[string][]string{"farm1": {"QA"}},
			farmDefault: "farm1",
			farm:        "farm2",
			connection:  "prod",
			wantFarms:   map[string][]string{"farm1": {"QA"}, "farm2": {"prod"}},
			wantDefault: "farm1",
		},
		{
			name:        "an empty farm name changes nothing",
			farms:       map[string][]string{"farm1": {"QA"}},
			farmDefault: "farm1",
			farm:        "",
			connection:  "prod",
			wantFarms:   map[string][]string{"farm1": {"QA"}},
			wantDefault: "farm1",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg := &config.ConnectionsFile{
				Farm: config.FarmConfig{
					Default: tt.farmDefault,
					List:    tt.farms,
				},
			}

			addConnectionToFarm(cfg, tt.farm, tt.connection)

			require.Equal(t, tt.wantFarms, cfg.Farm.List)
			require.Equal(t, tt.wantDefault, cfg.Farm.Default)
		})
	}
}
