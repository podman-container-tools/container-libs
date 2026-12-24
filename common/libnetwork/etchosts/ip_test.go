package etchosts

import (
	"errors"
	"net"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.podman.io/common/libnetwork/types"
	"go.podman.io/common/pkg/config"
)

type mockContainerNetwork struct {
	types.ContainerNetwork
	networks map[string]types.Network
}

func (m *mockContainerNetwork) NetworkInspect(nameOrID string) (types.Network, error) {
	n, ok := m.networks[nameOrID]
	if !ok {
		return types.Network{}, errors.New("network not found")
	}
	return n, nil
}

func TestGetBridgeGatewayIPs(t *testing.T) {
	tests := []struct {
		name      string
		netStatus map[string]types.StatusBlock
		networks  map[string]types.Network
		want      []string
	}{
		{
			name: "empty netStatus",
			want: nil,
		},
		{
			name: "single ipv4 bridge gateway",
			netStatus: map[string]types.StatusBlock{
				"podman": {
					Interfaces: map[string]types.NetInterface{
						"eth0": {
							Subnets: []types.NetAddress{
								{Gateway: net.ParseIP("10.88.0.1")},
							},
						},
					},
				},
			},
			networks: map[string]types.Network{
				"podman": {Driver: types.BridgeNetworkDriver},
			},
			want: []string{"10.88.0.1"},
		},
		{
			name: "single ipv6 bridge gateway",
			netStatus: map[string]types.StatusBlock{
				"podman": {
					Interfaces: map[string]types.NetInterface{
						"eth0": {
							Subnets: []types.NetAddress{
								{Gateway: net.ParseIP("fd00:acab:1337::1")},
							},
						},
					},
				},
			},
			networks: map[string]types.Network{
				"podman": {Driver: types.BridgeNetworkDriver},
			},
			want: []string{"fd00:acab:1337::1"},
		},
		{
			name: "dual stack bridge network ipv4 then ipv6",
			netStatus: map[string]types.StatusBlock{
				"podman": {
					Interfaces: map[string]types.NetInterface{
						"eth0": {
							Subnets: []types.NetAddress{
								{Gateway: net.ParseIP("10.88.0.1")},
								{Gateway: net.ParseIP("fd00:acab:1337::1")},
							},
						},
					},
				},
			},
			networks: map[string]types.Network{
				"podman": {Driver: types.BridgeNetworkDriver},
			},
			want: []string{"10.88.0.1", "fd00:acab:1337::1"},
		},
		{
			name: "dual stack bridge network ipv6 listed before ipv4 returns ipv4 first",
			netStatus: map[string]types.StatusBlock{
				"podman": {
					Interfaces: map[string]types.NetInterface{
						"eth0": {
							Subnets: []types.NetAddress{
								{Gateway: net.ParseIP("fd00:acab:1337::1")},
								{Gateway: net.ParseIP("10.88.0.1")},
							},
						},
					},
				},
			},
			networks: map[string]types.Network{
				"podman": {Driver: types.BridgeNetworkDriver},
			},
			want: []string{"10.88.0.1", "fd00:acab:1337::1"},
		},
		{
			name: "multiple subnets per ip version",
			netStatus: map[string]types.StatusBlock{
				"podman": {
					Interfaces: map[string]types.NetInterface{
						"eth0": {
							Subnets: []types.NetAddress{
								{Gateway: net.ParseIP("10.88.0.1")},
								{Gateway: net.ParseIP("10.89.0.1")},
								{Gateway: net.ParseIP("fd00:1::1")},
								{Gateway: net.ParseIP("fd00:2::1")},
							},
						},
					},
				},
			},
			networks: map[string]types.Network{
				"podman": {Driver: types.BridgeNetworkDriver},
			},
			want: []string{"10.88.0.1", "10.89.0.1", "fd00:1::1", "fd00:2::1"},
		},
		{
			name: "deduplicates gateways across subnets interfaces and networks",
			netStatus: map[string]types.StatusBlock{
				"net1": {
					Interfaces: map[string]types.NetInterface{
						"eth0": {
							Subnets: []types.NetAddress{
								{Gateway: net.ParseIP("10.88.0.1")},
								{Gateway: net.IP{10, 88, 0, 1}},
								{Gateway: net.ParseIP("fd00::1")},
								{Gateway: net.ParseIP("fd00:0::1")},
							},
						},
						"eth1": {
							Subnets: []types.NetAddress{
								{Gateway: net.ParseIP("10.88.0.1")},
								{Gateway: net.ParseIP("fd00::1")},
								{Gateway: net.ParseIP("fd00:0::1")},
							},
						},
					},
				},
				"net2": {
					Interfaces: map[string]types.NetInterface{
						"eth0": {
							Subnets: []types.NetAddress{
								{Gateway: net.ParseIP("10.88.0.1")},
								{Gateway: net.ParseIP("10.89.0.1")},
								{Gateway: net.ParseIP("fd00::1")},
								{Gateway: net.ParseIP("fd00:0::1")},
							},
						},
					},
				},
			},
			networks: map[string]types.Network{
				"net1": {Driver: types.BridgeNetworkDriver},
				"net2": {Driver: types.BridgeNetworkDriver},
			},
			want: []string{"10.88.0.1", "10.89.0.1", "fd00::1"},
		},
		{
			name: "deterministic order across multiple networks and interfaces",
			netStatus: map[string]types.StatusBlock{
				"net-c": {
					Interfaces: map[string]types.NetInterface{
						"eth1": {Subnets: []types.NetAddress{{Gateway: net.ParseIP("10.3.1.1")}, {Gateway: net.ParseIP("fd03:1::1")}}},
						"eth0": {Subnets: []types.NetAddress{{Gateway: net.ParseIP("10.3.0.1")}, {Gateway: net.ParseIP("fd03:0::1")}}},
					},
				},
				"net-a": {
					Interfaces: map[string]types.NetInterface{
						"eth1": {Subnets: []types.NetAddress{{Gateway: net.ParseIP("10.1.1.1")}, {Gateway: net.ParseIP("fd01:1::1")}}},
						"eth0": {Subnets: []types.NetAddress{{Gateway: net.ParseIP("10.1.0.1")}, {Gateway: net.ParseIP("fd01:0::1")}}},
					},
				},
				"net-b": {
					Interfaces: map[string]types.NetInterface{
						"eth0": {Subnets: []types.NetAddress{{Gateway: net.ParseIP("10.2.0.1")}, {Gateway: net.ParseIP("fd02:0::1")}}},
					},
				},
			},
			networks: map[string]types.Network{
				"net-a": {Driver: types.BridgeNetworkDriver},
				"net-b": {Driver: types.BridgeNetworkDriver},
				"net-c": {Driver: types.BridgeNetworkDriver},
			},
			want: []string{
				"10.1.0.1", "10.1.1.1", "10.2.0.1", "10.3.0.1", "10.3.1.1",
				"fd01::1", "fd01:1::1", "fd02::1", "fd03::1", "fd03:1::1",
			},
		},
		{
			name: "skips non-bridge drivers inspect errors and nil or empty gateways",
			netStatus: map[string]types.StatusBlock{
				"missing": {
					Interfaces: map[string]types.NetInterface{
						"eth0": {Subnets: []types.NetAddress{{Gateway: net.ParseIP("10.99.0.1")}}},
					},
				},
				"macvlan": {
					Interfaces: map[string]types.NetInterface{
						"eth0": {Subnets: []types.NetAddress{{Gateway: net.ParseIP("192.168.1.1")}}},
					},
				},
				"internal": {
					Interfaces: map[string]types.NetInterface{
						"eth0": {Subnets: []types.NetAddress{{Gateway: nil}, {Gateway: net.IP{}}}},
					},
				},
				"bridge": {
					Interfaces: map[string]types.NetInterface{
						"eth0": {Subnets: []types.NetAddress{{Gateway: net.ParseIP("10.88.0.1")}}},
					},
				},
			},
			networks: map[string]types.Network{
				"macvlan":  {Driver: types.MacVLANNetworkDriver},
				"internal": {Driver: types.BridgeNetworkDriver},
				"bridge":   {Driver: types.BridgeNetworkDriver},
			},
			want: []string{"10.88.0.1"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mockNet := &mockContainerNetwork{networks: tt.networks}
			// Run multiple iterations to catch nondeterministic map iteration.
			for range 20 {
				got := getBridgeGatewayIPs(tt.netStatus, mockNet)
				assert.Equal(t, tt.want, got)
			}
		})
	}
}

func TestGetHostContainersInternalIPs(t *testing.T) {
	tests := []struct {
		name     string
		opts     HostContainersInternalOptions
		wantIPs  []string
		wantPrev string
	}{
		{
			name: "config none returns nil",
			opts: HostContainersInternalOptions{
				Conf:        &config.Config{Containers: config.ContainersConfig{HostContainersInternalIP: "none"}},
				HostNetwork: true,
				PreferIP:    "169.254.1.2",
			},
			wantIPs:  nil,
			wantPrev: "",
		},
		{
			name: "config explicit ip overrides host network and prefer ip",
			opts: HostContainersInternalOptions{
				Conf:        &config.Config{Containers: config.ContainersConfig{HostContainersInternalIP: "192.0.2.1"}},
				HostNetwork: true,
				PreferIP:    "169.254.1.2",
			},
			wantIPs:  []string{"192.0.2.1"},
			wantPrev: "192.0.2.1",
		},
		{
			name: "host network returns 127.0.0.1",
			opts: HostContainersInternalOptions{
				Conf:        &config.Config{},
				HostNetwork: true,
				PreferIP:    "169.254.1.2",
			},
			wantIPs:  []string{"127.0.0.1"},
			wantPrev: "127.0.0.1",
		},
		{
			name: "prefer ip returns preferred ip",
			opts: HostContainersInternalOptions{
				Conf:     &config.Config{},
				PreferIP: "169.254.1.2",
			},
			wantIPs:  []string{"169.254.1.2"},
			wantPrev: "169.254.1.2",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.wantIPs, GetHostContainersInternalIPs(tt.opts))
			// Also verify deprecated single-IP wrapper returns first IP.
			assert.Equal(t, tt.wantPrev, GetHostContainersInternalIP(tt.opts))
		})
	}
}

func TestDeduplicateIPs(t *testing.T) {
	assert.Nil(t, deduplicateIPs([]string(nil)))
	assert.Nil(t, deduplicateIPs([]string{"", ""}))
	assert.Equal(t,
		[]string{"10.0.0.1", "fd00::1", "10.0.0.2"},
		deduplicateIPs([]string{"", "10.0.0.1", "fd00::1", "10.0.0.1", "10.0.0.2"}),
	)

	assert.Nil(t, deduplicateIPs([]net.IP{nil, {}}))
	assert.Equal(t,
		[]string{"10.88.0.1", "fd00::1", "10.89.0.1"},
		deduplicateIPs([]net.IP{
			nil,
			net.ParseIP("10.88.0.1"),
			{10, 88, 0, 1},
			net.ParseIP("fd00:0::1"),
			net.ParseIP("fd00::1"),
			{},
			net.ParseIP("10.89.0.1"),
		}),
	)
}
