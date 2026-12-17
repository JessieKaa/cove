package agent

import (
	"io"
	"os"
	"testing"

	"cove/internal/procstats"
)

func TestProcStatsAgentHelper(t *testing.T) {
	if os.Getenv("COVE_PROC_STATS_TEST_HELPER") != "1" {
		return
	}
	_, _ = io.Copy(io.Discard, os.Stdin)
	os.Exit(0)
}
func TestProcStatsAgentLifecycle(t *testing.T) {
	t.Setenv("COVE_PROC_STATS", "1")
	t.Setenv("COVE_PROC_STATS_TEST_HELPER", "1")
	old := procstats.Default
	procstats.Default = &procstats.Registry{}
	defer func() { procstats.Default = old }()
	req := RunRequest{Provider: ProviderClaude, ThreadID: "synthetic-thread"}
	p, err := newCLIProcess(req, os.Args[0], []string{"-test.run=^TestProcStatsAgentHelper$"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	in, err := p.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = p.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		in.Close()
		if p.ProcessState == nil {
			_ = p.kill()
			_ = p.Wait()
		}
	}()
	snap := procstats.SnapshotCurrent(procstats.Default)
	if len(snap.Children) != 1 || snap.Children[0].PID != p.Process.Pid || snap.Children[0].Kind != "agent" || snap.Children[0].ThreadID != "synthetic-thread" {
		t.Fatalf("unexpected children: %+v", snap.Children)
	}
	in.Close()
	if err = p.Wait(); err != nil {
		t.Fatal(err)
	}
	if got := procstats.SnapshotCurrent(procstats.Default).Children; len(got) != 0 {
		t.Fatalf("still registered: %+v", got)
	}
	final := procstats.Default.DrainFinal()
	if len(final) != 1 || final[0].PID != p.Process.Pid || (final[0].Status != "io_unavailable" && final[0].Status != "platform_unsupported") {
		t.Fatalf("final: %+v", final)
	}
}
