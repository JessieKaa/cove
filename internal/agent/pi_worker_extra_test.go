package agent

import (
	"context"
	"testing"
	"time"
)

func TestPiWorkerSlowAndTimeoutHandshake(t *testing.T) {
	_, dir := piTestFixture(t)
	t.Setenv("COVE_TEST_PI_DELAY", "4s")
	r := NewExecRunner()
	defer r.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	w, err := r.piAcquire(ctx, PiSessionRef{ThreadID: "slow", Workdir: dir})
	if err != nil {
		t.Fatal(err)
	}
	r.piPool.release(w)
	t.Setenv("COVE_PI_START_TIMEOUT_MS", "30")
	_, err = r.piAcquire(ctx, PiSessionRef{ThreadID: "timeout", Workdir: dir})
	if err == nil {
		t.Fatal("expected handshake timeout")
	}
}
func TestPiWorkerCloseThreadDuringStartup(t *testing.T) {
	_, dir := piTestFixture(t)
	t.Setenv("COVE_TEST_PI_DELAY", "2s")
	r := NewExecRunner()
	defer r.Close()
	done := make(chan error, 1)
	go func() {
		_, err := r.piAcquire(context.Background(), PiSessionRef{ThreadID: "starting", Workdir: dir})
		done <- err
	}()
	deadline := time.Now().Add(time.Second)
	for {
		r.piPool.mu.Lock()
		n := len(r.piPool.starts)
		r.piPool.mu.Unlock()
		if n > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("startup not registered")
		}
		time.Sleep(time.Millisecond)
	}
	r.CloseThread("starting")
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("startup should be cancelled")
		}
	case <-time.After(time.Second):
		t.Fatal("startup not cancelled")
	}
}
func TestPiWorkerLegacyModels(t *testing.T) {
	_, dir := piTestFixture(t)
	t.Setenv("COVE_TEST_PI_LEGACY", "1")
	r := NewExecRunner()
	defer r.Close()
	models, err := r.PiAvailableModels(t.Context(), PiSessionRef{ThreadID: "legacy", Workdir: dir})
	if err != nil || len(models) != 1 || models[0].Provider != "cpa_local" || models[0].ID != "test" {
		t.Fatalf("models %+v err %v", models, err)
	}
}
func TestPiWorkerRebuildAfterCrash(t *testing.T) {
	_, dir := piTestFixture(t)
	t.Setenv("COVE_TEST_PI_CRASH_ONCE", "1")
	r := NewExecRunner()
	defer r.Close()
	ref := PiSessionRef{ThreadID: "crash", Workdir: dir, SessionID: "s"}
	if _, err := r.PiRunAction(t.Context(), ref, "get_session_stats", nil); err == nil {
		t.Fatal("expected crash")
	}
	state, err := r.PiSessionState(t.Context(), ref)
	if err != nil || state.SessionID != "s" {
		t.Fatalf("rebuild: %+v %v", state, err)
	}
}
func TestPiWorkerLeaseRenewalCap(t *testing.T) {
	p := newPiWorkerPool()
	p.lease("t", true)
	p.mu.Lock()
	lease := p.leases["t"]
	lease.start = time.Now().Add(-31 * time.Minute)
	lease.until = time.Now().Add(-time.Second)
	p.leases["t"] = lease
	p.mu.Unlock()
	p.lease("t", true)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.leases["t"].until.After(time.Now()) {
		t.Fatal("expired lease renewed beyond cap")
	}
}
func TestPiWorkerZeroDisablesEviction(t *testing.T) {
	_, dir := piTestFixture(t)
	t.Setenv("COVE_PI_IDLE_TIMEOUT_MS", "0")
	t.Setenv("COVE_PI_MAX_WARM", "0")
	r := NewExecRunner()
	defer r.Close()
	for _, id := range []string{"a", "b", "c"} {
		if _, err := r.PiSessionState(t.Context(), PiSessionRef{ThreadID: id, Workdir: dir}); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(80 * time.Millisecond)
	r.piPool.mu.Lock()
	defer r.piPool.mu.Unlock()
	if len(r.piPool.workers) != 3 {
		t.Fatalf("workers: %d", len(r.piPool.workers))
	}
}
func TestPiWorkerWarmLRU(t *testing.T) {
	_, dir := piTestFixture(t)
	t.Setenv("COVE_PI_MAX_WARM", "1")
	t.Setenv("COVE_PI_IDLE_TIMEOUT_MS", "0")
	r := NewExecRunner()
	defer r.Close()
	for _, id := range []string{"one", "two"} {
		if _, err := r.PiSessionState(t.Context(), PiSessionRef{ThreadID: id, Workdir: dir}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Millisecond)
	}
	r.piPool.mu.Lock()
	defer r.piPool.mu.Unlock()
	if len(r.piPool.workers) != 1 {
		t.Fatalf("workers %d", len(r.piPool.workers))
	}
	for _, w := range r.piPool.workers {
		if w.thread != "two" {
			t.Fatalf("wrong worker %q", w.thread)
		}
	}
}
