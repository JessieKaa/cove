package agent

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestExecRunnerImplementsPiController(t *testing.T) {
	var runner Runner = NewExecRunner()
	defer runner.(*ExecRunner).Close()
	if _, ok := runner.(PiController); !ok {
		t.Fatal("ExecRunner does not expose PiController")
	}
}

func TestPiSessionActionsRebindWorker(t *testing.T) {
	for _, method := range []string{"new_session", "switch_session", "fork", "clone"} {
		t.Run(method, func(t *testing.T) {
			_, dir := piTestFixture(t)
			t.Setenv("COVE_TEST_PI_IDENTITIES", "1")
			r := NewExecRunner()
			defer r.Close()
			var controller PiController = r
			old := PiSessionRef{ThreadID: "thread", Workdir: dir, SessionID: "original"}
			before, err := controller.PiSessionState(context.Background(), old)
			if err != nil || before.SessionID != "original" {
				t.Fatalf("before %+v %v", before, err)
			}
			result, err := controller.PiRunAction(context.Background(), old, method, nil)
			if err != nil {
				t.Fatal(err)
			}
			var data struct {
				SessionID string `json:"sessionId"`
			}
			if err = json.Unmarshal([]byte(result), &data); err != nil || data.SessionID != "next-"+method {
				t.Fatalf("result %s %v", result, err)
			}
			next := old
			next.SessionID = data.SessionID
			state, err := controller.PiSessionState(context.Background(), next)
			if err != nil || state.SessionID != next.SessionID {
				t.Fatalf("new state %+v %v", state, err)
			}
			models, err := controller.PiAvailableModels(context.Background(), next)
			if err != nil || len(models) != 1 || models[0].ID != next.SessionID {
				t.Fatalf("models %+v %v", models, err)
			}
			stats, err := controller.PiRunAction(context.Background(), next, "get_session_stats", nil)
			if err != nil || !strings.Contains(stats, `"sessionId":"`+next.SessionID+`"`) {
				t.Fatalf("stats %s %v", stats, err)
			}
			starts, err := os.ReadFile(os.Getenv("COVE_TEST_PI_STARTS"))
			if err != nil || strings.Count(string(starts), "start") != 1 {
				t.Fatalf("new identity did not reuse the worker: %q %v", starts, err)
			}
			oldState, err := controller.PiSessionState(context.Background(), old)
			if err != nil || oldState.SessionID != "original" {
				t.Fatalf("old identity %+v %v", oldState, err)
			}
		})
	}
}
func TestPiCancelledSwitchPreservesIdentity(t *testing.T) {
	_, dir := piTestFixture(t)
	t.Setenv("COVE_TEST_PI_IDENTITIES", "1")
	r := NewExecRunner()
	defer r.Close()
	ref := PiSessionRef{ThreadID: "thread", Workdir: dir, SessionID: "original"}
	raw, err := r.PiRunAction(t.Context(), ref, "switch_session", map[string]any{"cancelled": true})
	if err != nil || !strings.Contains(raw, `"sessionId":"original"`) {
		t.Fatalf("%s %v", raw, err)
	}
	state, err := r.PiSessionState(t.Context(), ref)
	if err != nil || state.SessionID != "original" {
		t.Fatalf("%+v %v", state, err)
	}
}
func TestPiUnknownIdentityDiscardsWorker(t *testing.T) {
	_, dir := piTestFixture(t)
	t.Setenv("COVE_TEST_PI_SWITCH_EOF", "1")
	r := NewExecRunner()
	defer r.Close()
	ref := PiSessionRef{ThreadID: "thread", Workdir: dir, SessionID: "s"}
	if _, err := r.PiRunAction(t.Context(), ref, "switch_session", nil); err == nil {
		t.Fatal("expected identity failure")
	}
	r.piPool.mu.Lock()
	n := len(r.piPool.workers)
	r.piPool.mu.Unlock()
	if n != 0 {
		t.Fatalf("uncertain worker still registered: %d", n)
	}
}
func TestPiTransitionRejectsOtherBorrowers(t *testing.T) {
	_, dir := piTestFixture(t)
	r := NewExecRunner()
	defer r.Close()
	ref := PiSessionRef{ThreadID: "thread", Workdir: dir, SessionID: "s"}
	w, err := r.piAcquire(t.Context(), ref)
	if err != nil {
		t.Fatal(err)
	}
	defer r.piPool.release(w)
	if err = r.piPool.beginTransition(w); err != nil {
		t.Fatal(err)
	}
	if _, err = r.PiSessionState(t.Context(), ref); err == nil {
		t.Fatal("state request was allowed during identity transition")
	}
	if err = r.piPool.rebind(w, "new"); err != nil {
		t.Fatal(err)
	}
}
