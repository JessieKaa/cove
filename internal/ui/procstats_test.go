package coveui

import (
	"os"
	"testing"

	"cove/internal/procstats"
)

func TestTerminalProcStatsExitBeforeRegistration(t *testing.T) {
	old := procstats.Default
	procstats.Default = &procstats.Registry{}
	defer func() { procstats.Default = old }()
	state := &terminalProcStats{label: "terminal-tray"}
	state.exit(0)
	state.register(os.Getpid())
	if got := procstats.SnapshotCurrent(procstats.Default).Children; len(got) != 0 {
		t.Fatalf("leaked registration: %+v", got)
	}
	final := procstats.Default.DrainFinal()
	if len(final) != 1 || final[0].Kind != "terminal" || final[0].Label != "terminal-tray" {
		t.Fatalf("final: %+v", final)
	}
}
func TestTerminalProcStatsDisabled(t *testing.T) {
	t.Setenv("COVE_PROC_STATS", "0")
	start, exit := terminalProcCallbacks("terminal-tray")
	if start != nil || exit != nil {
		t.Fatal("disabled callbacks installed")
	}
}
