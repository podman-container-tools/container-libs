package sysinfo

import (
	"errors"
	"os"
	"path"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

func TestReadProcBool(t *testing.T) {
	tmpDir := t.TempDir()

	procFile := filepath.Join(tmpDir, "read-proc-bool")
	err := os.WriteFile(procFile, []byte("1"), 0o644)
	require.NoError(t, err)

	if !readProcBool(procFile) {
		t.Fatal("expected proc bool to be true, got false")
	}

	if err := os.WriteFile(procFile, []byte("0"), 0o644); err != nil {
		t.Fatal(err)
	}
	if readProcBool(procFile) {
		t.Fatal("expected proc bool to be false, got true")
	}

	if readProcBool(path.Join(tmpDir, "no-exist")) {
		t.Fatal("should be false for non-existent entry")
	}
}

func TestApplyCgroupControllers(t *testing.T) {
	sysInfo := &SysInfo{}
	applyCgroupControllers(sysInfo, nil, t.TempDir(), t.TempDir(), true)
	require.Equal(t, &SysInfo{}, sysInfo)

	controllersCgroup := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(controllersCgroup, "cpuset.cpus.effective"), []byte("0-3\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(controllersCgroup, "cpuset.mems.effective"), []byte("0\n"), 0o644))
	ownCgroup := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(ownCgroup, "memory.swap.max"), []byte("max\n"), 0o644))

	sysInfo = &SysInfo{}
	applyCgroupControllers(sysInfo, []string{"cpuset", "cpu", "io", "memory", "pids"}, controllersCgroup, ownCgroup, true)
	require.Equal(t, &SysInfo{
		cgroupMemInfo: cgroupMemInfo{MemoryLimit: true, SwapLimit: true, MemoryReservation: true},
		cgroupCPUInfo: cgroupCPUInfo{CPUShares: true, CPUCfsPeriod: true, CPUCfsQuota: true},
		cgroupBlkioInfo: cgroupBlkioInfo{
			BlkioWeight: true, BlkioWeightDevice: true,
			BlkioReadBpsDevice: true, BlkioWriteBpsDevice: true,
			BlkioReadIOpsDevice: true, BlkioWriteIOpsDevice: true,
		},
		cgroupCpusetInfo: cgroupCpusetInfo{Cpuset: true, Cpus: "0-3", Mems: "0"},
		cgroupPids:       cgroupPids{PidsLimit: true},
	}, sysInfo)

	// Swap the dirs: memory.swap.max is only read from ownCgroup and the
	// cpuset files only from controllersCgroup, so neither is found.
	sysInfo = &SysInfo{}
	applyCgroupControllers(sysInfo, []string{"cpuset", "memory"}, ownCgroup, controllersCgroup, true)
	require.False(t, sysInfo.SwapLimit)
	require.Equal(t, cgroupCpusetInfo{Cpuset: true}, sysInfo.cgroupCpusetInfo)
}

func TestNew(t *testing.T) {
	sysInfo := New(false)
	require.NotNil(t, sysInfo)
	checkSysInfo(t, sysInfo)

	sysInfo = New(true)
	require.NotNil(t, sysInfo)
	checkSysInfo(t, sysInfo)
}

func checkSysInfo(t *testing.T, sysInfo *SysInfo) {
	// Check if Seccomp is supported, via CONFIG_SECCOMP.then sysInfo.Seccomp must be TRUE , else FALSE
	if err := unix.Prctl(unix.PR_GET_SECCOMP, 0, 0, 0, 0); err != unix.EINVAL {
		// Make sure the kernel has CONFIG_SECCOMP_FILTER.
		if err := unix.Prctl(unix.PR_SET_SECCOMP, unix.SECCOMP_MODE_FILTER, 0, 0, 0); err != unix.EINVAL {
			require.True(t, sysInfo.Seccomp)
		}
	} else {
		require.False(t, sysInfo.Seccomp)
	}
}

func TestNewAppArmorEnabled(t *testing.T) {
	// Check if AppArmor is supported. then it must be TRUE , else FALSE
	if _, err := os.Stat("/sys/kernel/security/apparmor"); err != nil {
		t.Skip("App Armor Must be Enabled")
	}

	sysInfo := New(true)
	require.True(t, sysInfo.AppArmor)
}

func TestNewAppArmorDisabled(t *testing.T) {
	// Check if AppArmor is supported. then it must be TRUE , else FALSE
	if _, err := os.Stat("/sys/kernel/security/apparmor"); !errors.Is(err, os.ErrNotExist) {
		t.Skip("App Armor Must be Disabled")
	}

	sysInfo := New(true)
	require.False(t, sysInfo.AppArmor)
}

func TestNumCPU(t *testing.T) {
	cpuNumbers := NumCPU()
	if cpuNumbers <= 0 {
		t.Fatal("CPU returned must be greater than zero")
	}
}
