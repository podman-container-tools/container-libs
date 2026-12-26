package rootlessnetns

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.podman.io/common/libnetwork/types"
	"go.podman.io/storage/pkg/unshare"
	"golang.org/x/sys/unix"
)

func Test_refCount(t *testing.T) {
	tests := []struct {
		name    string
		content string
		inc     int
		want    int
	}{
		{
			name: "init counter",
			inc:  1,
			want: 1,
		},
		{
			name: "simple add",
			inc:  5,
			want: 5,
		},
		{
			name:    "add multiple with content",
			content: "0",
			inc:     5,
			want:    5,
		},
		{
			name:    "add multiple with high number content",
			content: "5500",
			inc:     2,
			want:    5502,
		},
		{
			name:    "simple dec",
			content: "5",
			inc:     -5,
			want:    0,
		},
		{
			name:    "dec negative should not go below 0",
			content: "0",
			inc:     -5,
			want:    0,
		},
		{
			name:    "dec multiple with high number content",
			content: "9800",
			inc:     -100,
			want:    9700,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			file := filepath.Join(dir, refCountFile)
			if tt.content != "" {
				err := os.WriteFile(file, []byte(tt.content), 0o700)
				assert.NoError(t, err, "write file error")
			}

			got, err := refCount(dir, tt.inc)
			assert.NoError(t, err, "refCount() error")
			assert.Equal(t, tt.want, got, "counter is equal")
			content, err := os.ReadFile(file)
			assert.NoError(t, err, "read file error")
			assert.Equal(t, strconv.Itoa(tt.want), string(content), "file content after refCount()")
		})
	}
}

func TestRenewResolvConfMount(t *testing.T) {
	if unshare.IsRootless() {
		t.Skip("this test needs to be run as root")
	}

	// Run in a new mount namespace where /etc and /run can be replaced.
	const childEnv = "_TEST_RENEW_RESOLV_CONF_MOUNT"
	if os.Getenv(childEnv) == "" {
		cmd := exec.Command("/proc/self/exe", "-test.run=^"+t.Name()+"$", "-test.v")
		cmd.Env = append(os.Environ(), childEnv+"=1")
		cmd.SysProcAttr = &syscall.SysProcAttr{Unshareflags: unix.CLONE_NEWNS}
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, string(out))
		return
	}

	hostEtc := t.TempDir()
	replaceHostFile := func(nameserver string) {
		tmp := filepath.Join(hostEtc, "tmp")
		require.NoError(t, os.WriteFile(tmp, []byte("nameserver "+nameserver+"\n"), 0o644))
		require.NoError(t, os.Rename(tmp, filepath.Join(hostEtc, resolvConfName)))
	}
	replaceHostFile("127.0.0.53")
	require.NoError(t, unix.Mount(hostEtc, "/etc", "", unix.MS_BIND, ""))
	require.NoError(t, unix.Mount("", "/run", "tmpfs", 0, ""))
	// used for the real nameservers when the host file only has 127.0.0.53
	const resolvedConf = "/run/systemd/resolve/resolv.conf"
	require.NoError(t, os.MkdirAll(filepath.Dir(resolvedConf), 0o755))
	require.NoError(t, os.WriteFile(resolvedConf, []byte("nameserver 192.0.2.1\n"), 0o644))

	n, err := New(t.TempDir(), nil)
	require.NoError(t, err)
	n.info = &types.RootlessNetnsInfo{
		IPAddresses:   []net.IP{net.ParseIP("192.0.2.100")},
		DnsForwardIps: []string{"169.254.1.1"},
	}
	require.NoError(t, n.serializeInfo())
	require.NoError(t, n.writeResolvConf(n.getPath(resolvConfName)))
	nsPath := n.getPath(rootlessNetnsDir)
	require.NoError(t, os.Symlink("/proc/self/ns/net", nsPath))

	// no aardvark-dns running
	require.NoError(t, n.RenewResolvConfMount())

	// process with its own mount namespace in place of aardvark-dns
	cmd := exec.Command("sh", "-c", `mount --bind "$1" /etc/resolv.conf && echo && exec cat`, "sh", n.getPath(resolvConfName))
	cmd.SysProcAttr = &syscall.SysProcAttr{Unshareflags: unix.CLONE_NEWNS}
	cmd.Stderr = os.Stderr
	stdin, err := cmd.StdinPipe()
	require.NoError(t, err)
	stdout, err := cmd.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, cmd.Start())
	defer func() {
		stdin.Close()
		assert.NoError(t, cmd.Wait())
	}()
	_, err = stdout.Read(make([]byte, 1))
	require.NoError(t, err, "wait for mounts")

	pidFile := n.getPath(aardvarkPidFile)
	require.NoError(t, os.MkdirAll(filepath.Dir(pidFile), 0o700))
	require.NoError(t, os.WriteFile(pidFile, []byte(strconv.Itoa(cmd.Process.Pid)), 0o600))

	readFile := func(path string) string {
		content, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(cmd.Process.Pid), path))
		require.NoError(t, err)
		return string(content)
	}

	assertNoNewMount := func() {
		mounts := readFile("mountinfo")
		require.NoError(t, n.RenewResolvConfMount())
		assert.Equal(t, mounts, readFile("mountinfo"), "nothing new is mounted")
	}
	assertNoNewMount()

	for _, tt := range []struct{ hostFile, resolved, want string }{
		{"127.0.0.53", "192.0.2.1", "192.0.2.1"},
		{"127.0.0.53", "192.0.2.2", "192.0.2.2"},
		{"127.0.0.53", "192.0.2.3", "192.0.2.3"},
		// the netns has the same address as the host, so this is local there
		{"192.0.2.100", "", "192.0.2.100"},
		// no IPv6 in the netns
		{"2001:db8::1", "", "8.8.8.8\nnameserver 8.8.4.4"},
	} {
		require.NoError(t, os.WriteFile(resolvedConf, []byte("nameserver "+tt.resolved+"\n"), 0o644))
		replaceHostFile(tt.hostFile)
		require.Equal(t, "nameserver "+tt.hostFile+"\n", readFile("root/etc/resolv.conf"), "mount is gone after the file was replaced")
		n.info = nil
		runInOtherMounts(t, n)
		want := "nameserver 169.254.1.1\nnameserver " + tt.want + "\n"
		assert.Equal(t, want, readFile("root/etc/resolv.conf"))
		content, err := os.ReadFile(n.getPath(resolvConfName))
		require.NoError(t, err)
		assert.Equal(t, want, string(content), "file for the next mounts")
		assertNoNewMount()
	}

	// a different nameserver on the host that works in the netns is used directly
	replaceHostFile("192.0.2.4")
	assertNoNewMount()
	assert.Equal(t, "nameserver 192.0.2.4\n", readFile("root/etc/resolv.conf"))

	// our file is not replaced again even if it has no nameserver that works in the netns
	n.info.DnsForwardIps = nil
	require.NoError(t, n.serializeInfo())
	replaceHostFile("192.0.2.100")
	require.NoError(t, n.RenewResolvConfMount())
	require.Equal(t, "nameserver 192.0.2.100\n", readFile("root/etc/resolv.conf"))
	assertNoNewMount()

	// must not touch a process in another netns
	replaceHostFile("127.0.0.53")
	require.NoError(t, os.Remove(nsPath))
	require.NoError(t, os.WriteFile(nsPath, nil, 0o600))
	assertNoNewMount()
}

// runInOtherMounts calls RenewResolvConfMount like netavark setup and teardown do,
// on a thread where our own resolv.conf is mounted. The host file must still be used.
func runInOtherMounts(t *testing.T, n *Netns) {
	errChan := make(chan error)
	go func() {
		runtime.LockOSThread()
		errChan <- func() error {
			if err := unix.Unshare(unix.CLONE_NEWNS); err != nil {
				return err
			}
			if err := unix.Mount(n.getPath(resolvConfName), "/etc/resolv.conf", "", unix.MS_BIND, ""); err != nil {
				return err
			}
			return n.RenewResolvConfMount()
		}()
	}()
	require.NoError(t, <-errChan)
}
