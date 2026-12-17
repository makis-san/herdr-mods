package acct

import (
	"errors"
	"os"
	"runtime"
	"strconv"
	"strings"
	"syscall"
)

func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// procStart is a process's start time in clock ticks since boot (Linux), so a
// reused pid isn't mistaken for the launch the ledger recorded. 0 where the
// platform doesn't expose it cheaply; callers then trust the pid alone.
func procStart(pid int) uint64 {
	if runtime.GOOS != "linux" {
		return 0
	}
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return 0
	}
	s := string(b)
	// comm may contain spaces and parens; fields resume after the last ')'.
	i := strings.LastIndexByte(s, ')')
	if i < 0 {
		return 0
	}
	f := strings.Fields(s[i+1:])
	// After ')': state is field 3, starttime is field 22 -> index 19.
	if len(f) < 20 {
		return 0
	}
	v, _ := strconv.ParseUint(f[19], 10, 64)
	return v
}

// SameProcess reports whether pid is still the process that started at start.
func SameProcess(pid int, start uint64) bool {
	if !processAlive(pid) {
		return false
	}
	if start == 0 {
		return true
	}
	now := procStart(pid)
	return now == 0 || now == start
}
