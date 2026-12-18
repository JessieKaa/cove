package remote

import (
	"os"
	"strings"
	"testing"
	"time"

	"cove/internal/procstats"
)

func TestConfigureServeProcStats(t *testing.T) {
	t.Setenv("COVE_PROC_STATS", "0")
	t.Setenv("COVE_PROC_STATS_INTERVAL_MS", "")

	if err := configureServeProcStats(false, 5); err == nil {
		t.Fatal("expected interval below minimum to fail")
	}
	if err := configureServeProcStats(false, 0); err != nil || procstats.Enabled() {
		t.Fatalf("disabled config: err=%v enabled=%v", err, procstats.Enabled())
	}
	if err := configureServeProcStats(false, 7000); err == nil {
		t.Fatal("expected interval without probe switch to fail")
	}
	if err := configureServeProcStats(true, 0); err != nil || !procstats.Enabled() {
		t.Fatalf("enabled config: err=%v enabled=%v", err, procstats.Enabled())
	}
	if got := procstats.Interval(); got != 5*time.Second {
		t.Fatalf("default interval = %s, want 5s", got)
	}
	if err := configureServeProcStats(true, 7000); err != nil || procstats.Interval() != 7*time.Second {
		t.Fatalf("interval config: err=%v interval=%s", err, procstats.Interval())
	}

	// The switch must also be reflected in the generated launchd plist when
	// --print-launchd is invoked with --proc-stats.
	plist := RenderLaunchdPlist("/usr/local/bin/cove-serve", "127.0.0.1:8420", "Lab")
	compact := strings.Join(strings.Fields(plist), " ")
	if !strings.Contains(compact, "<key>COVE_PROC_STATS</key> <string>1</string>") {
		t.Fatalf("launchd plist missing probe switch:\n%s", plist)
	}
	if !strings.Contains(compact, "<key>COVE_PROC_STATS_INTERVAL_MS</key> <string>7000</string>") {
		t.Fatalf("launchd plist missing probe interval:\n%s", plist)
	}

	if err := RunServeCLI([]string{"--print-launchd", "--proc-stats-interval-ms", "5"}, "v-test"); err == nil {
		t.Fatal("expected invalid --proc-stats-interval-ms to fail")
	}
	_ = os.Unsetenv("COVE_PROC_STATS_INTERVAL_MS")
}
