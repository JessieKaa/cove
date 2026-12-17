//go:build linux

package agent

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestPiWorkerHandshakeTimeoutKillsProcessGroup(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux process fixture")
	}
	dir := t.TempDir()
	pidfile := filepath.Join(dir, "child")
	bin := filepath.Join(dir, "pi")
	script := fmt.Sprintf("#!/bin/sh\ntrap '' TERM\n/bin/sleep 30 &\necho $! > %q\nwait\n", pidfile)
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("COVE_PI_START_TIMEOUT_MS", "200")
	t.Setenv("COVE_PI_SESSION_SHUTDOWN_TIMEOUT_MS", "50")
	p := newPiWorkerPool()
	defer p.closeAll()
	_, err := p.acquire(context.Background(), bin, RunRequest{Provider: ProviderPi, ThreadID: "hung", WorktreePath: dir})
	if err == nil {
		t.Fatal("expected handshake timeout")
	}
	raw, err := os.ReadFile(pidfile)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
	until := time.Now().Add(3 * time.Second)
	for time.Now().Before(until) {
		stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
		if os.IsNotExist(err) || strings.Contains(string(stat), ") Z ") {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("child %d survived process-group shutdown", pid)
}
