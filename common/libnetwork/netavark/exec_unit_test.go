//go:build linux || freebsd

package netavark

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestExecBinaryLargeOutput(t *testing.T) {
	// Larger than the default pipe buffer (64 KiB), so the binary blocks
	// on write until its stdout is read.
	value := strings.Repeat("a", 256*1024)

	binary := filepath.Join(t.TempDir(), "netavark")
	script := "#!/bin/sh\ncat > /dev/null\nprintf '{\"value\":\"" + value + "\"}'\n"
	require.NoError(t, os.WriteFile(binary, []byte(script), 0o755))

	n := &netavarkNetwork{}
	result := map[string]string{}
	done := make(chan error, 1)
	go func() {
		done <- n.execBinary(binary, nil, map[string]string{}, &result, nil)
	}()

	select {
	case err := <-done:
		require.NoError(t, err)
		assert.Equal(t, value, result["value"])
	case <-time.After(30 * time.Second):
		t.Fatal("execBinary did not return, it likely deadlocked on the stdout pipe")
	}
}

func TestExecBinaryError(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "netavark")
	script := "#!/bin/sh\ncat > /dev/null\nprintf '{\"error\":\"some failure\"}'\nexit 3\n"
	require.NoError(t, os.WriteFile(binary, []byte(script), 0o755))

	n := &netavarkNetwork{}
	err := n.execBinary(binary, nil, map[string]string{}, nil, nil)

	var netavarkErr *netavarkError
	require.ErrorAs(t, err, &netavarkErr)
	assert.Equal(t, 3, netavarkErr.exitCode)
	assert.Equal(t, "some failure", netavarkErr.Msg)
	assert.NoError(t, netavarkErr.err)
}
