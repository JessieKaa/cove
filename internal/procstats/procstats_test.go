package procstats

import (
	"bytes"
	"context"
	"os"
	"sync"
	"testing"
	"time"
)

func TestConfigAndDisabled(t *testing.T) {
	t.Setenv("COVE_PROC_STATS", "0")
	t.Setenv("COVE_PROC_STATS_INTERVAL_MS", "5")
	if Enabled() || Interval() != time.Second {
		t.Fatal("unexpected config")
	}
	var output bytes.Buffer
	Start(context.Background(), nil, nil, &output)
	if output.Len() != 0 {
		t.Fatal("disabled collector emitted output")
	}
	t.Setenv("COVE_PROC_STATS_INTERVAL_MS", "invalid")
	if Interval() != 5*time.Second {
		t.Fatal("invalid interval")
	}
}
func TestRemoteOptInLifetime(t *testing.T) {
	t.Setenv("COVE_PROC_STATS", "0")
	release := AcquireRemote()
	if !Enabled() {
		t.Fatal("remote lease did not enable tracking")
	}
	release()
	release()
	if Enabled() {
		t.Fatal("remote lease did not release tracking")
	}
}
func TestRegistryConcurrentFinish(t *testing.T) {
	r := &Registry{}
	h := r.Register(os.Getpid(), 0, Labels{Kind: "agent"})
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); h.Update(Labels{Kind: "worker"}); h.Finish(nil) }()
	}
	wg.Wait()
	if got := len(r.entriesCopy()); got != 0 {
		t.Fatalf("entries: %d", got)
	}
	if got := len(r.DrainFinal()); got != 1 {
		t.Fatalf("final: %d", got)
	}
	if got := len(r.DrainFinal()); got != 0 {
		t.Fatalf("final not drained: %d", got)
	}
}
