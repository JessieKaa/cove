package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestHelperPiWorker(t *testing.T) {
	if os.Getenv("COVE_TEST_PI_WORKER") != "1" {
		return
	}
	f, _ := os.OpenFile(os.Getenv("COVE_TEST_PI_STARTS"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	fmt.Fprintln(f, "start")
	f.Close()
	crash := false
	if os.Getenv("COVE_TEST_PI_CRASH_ONCE") == "1" {
		marker, e := os.OpenFile(os.Getenv("COVE_TEST_PI_STARTS")+".crashed", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e == nil {
			marker.Close()
			crash = true
		}
	}
	scan := bufio.NewScanner(os.Stdin)
	enc := json.NewEncoder(os.Stdout)
	session := "s"
	if os.Getenv("COVE_TEST_PI_IDENTITIES") == "1" {
		args := strings.Fields(os.Getenv("COVE_TEST_PI_ARGUMENTS"))
		for i := 0; i+1 < len(args); i++ {
			if args[i] == "--session" {
				session = args[i+1]
			}
		}
	}
	var held map[string]any
	for scan.Scan() {
		var m map[string]any
		_ = json.Unmarshal(scan.Bytes(), &m)
		typ, _ := m["type"].(string)
		id := m["id"]
		if typ == "get_session_stats" && os.Getenv("COVE_TEST_PI_REORDER") == "1" {
			if held == nil {
				held = m
				continue
			}
			enc.Encode(map[string]any{"type": "bash_execution_update", "delta": "interleaved"})
			for _, req := range []map[string]any{m, held} {
				enc.Encode(map[string]any{"id": req["id"], "type": "response", "command": typ, "success": true, "data": map[string]any{"echo": req["value"]}})
			}
			held = nil
			continue
		}
		if typ == "get_state" && os.Getenv("COVE_TEST_PI_DELAY") != "" {
			delay := 150 * time.Millisecond
			if d, err := time.ParseDuration(os.Getenv("COVE_TEST_PI_DELAY")); err == nil {
				delay = d
			}
			time.Sleep(delay)
		}
		data := any(map[string]any{})
		switch typ {
		case "get_state":
			data = map[string]any{"sessionId": session, "thinkingLevel": "high", "model": map[string]any{"id": "m", "provider": "p"}}
		case "new_session", "switch_session", "fork", "clone":
			if os.Getenv("COVE_TEST_PI_SWITCH_EOF") == "1" {
				enc.Encode(map[string]any{"id": id, "type": "response", "command": typ, "success": true, "data": map[string]any{"cancelled": false}})
				os.Exit(0)
			}
			if m["cancelled"] == true {
				data = map[string]any{"cancelled": true}
			} else {
				session = "next-" + typ
				data = map[string]any{"cancelled": false}
			}
		case "get_available_models":
			if os.Getenv("COVE_TEST_PI_LEGACY") == "1" {
				enc.Encode(map[string]any{"id": id, "type": "response", "command": typ, "success": false, "error": "unknown command"})
				continue
			}
			modelID := "m"
			if os.Getenv("COVE_TEST_PI_IDENTITIES") == "1" {
				modelID = session
			}
			data = map[string]any{"models": []any{map[string]any{"id": modelID, "name": "Model", "provider": "p", "input": []string{"image"}, "reasoning": true}}}
		case "get_commands":
			data = map[string]any{"commands": []any{map[string]any{"name": "skill:test", "source": "skill", "sourceInfo": map[string]any{"baseDir": "/tmp/pkg"}}}}
		case "get_session_stats":
			if crash {
				os.Exit(7)
			}
			data = map[string]any{"echo": m["value"], "sessionId": session}
		case "prompt":
			enc.Encode(map[string]any{"id": id, "type": "response", "command": typ, "success": true, "data": map[string]any{"disposition": "started"}})
			enc.Encode(map[string]any{"type": "message_update", "assistantMessageEvent": map[string]any{"type": "text_delta", "delta": "hello"}})
			enc.Encode(map[string]any{"type": "agent_settled"})
			continue
		}
		enc.Encode(map[string]any{"id": id, "type": "response", "command": typ, "success": true, "data": data})
	}
	os.Exit(0)
}
func piTestFixture(t *testing.T) (string, string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}
	dir := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "pi")
	script := fmt.Sprintf("#!/bin/sh\nif [ \"$1\" = --list-models ]; then echo 'cpa_local test 32K 4K yes'; exit; fi\nexport COVE_TEST_PI_ARGUMENTS=\"$*\"\nexec %q -test.run=^TestHelperPiWorker$\n", exe)
	if err = os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("COVE_TEST_PI_WORKER", "1")
	t.Setenv("COVE_TEST_PI_STARTS", filepath.Join(dir, "starts"))
	t.Setenv("COVE_PI_BINARY", bin)
	// Isolate Pi settings (including enabledModels) from the developer machine.
	t.Setenv("PI_CODING_AGENT_DIR", filepath.Join(dir, "agent"))
	t.Setenv("COVE_PI_SESSION_SHUTDOWN_TIMEOUT_MS", "100")
	return bin, dir
}
func TestPiWorkerReuseControllerAndConcurrentCalls(t *testing.T) {
	_, dir := piTestFixture(t)
	t.Setenv("COVE_TEST_PI_DELAY", "1")
	r := NewExecRunner()
	defer r.Close()
	ref := PiSessionRef{ThreadID: "t", Workdir: dir, SessionID: "s"}
	var wg sync.WaitGroup
	errs := make(chan error, 12)
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			res, err := r.PiRunAction(context.Background(), ref, "get_session_stats", map[string]any{"value": i})
			if err == nil && !strings.Contains(res, fmt.Sprintf(`"echo":%d`, i)) {
				err = fmt.Errorf("mismatched response %q", res)
			}
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	state, err := r.PiSessionState(t.Context(), ref)
	if err != nil || state.SessionID != "s" || state.ModelID != "m" {
		t.Fatalf("state %+v %v", state, err)
	}
	models, err := r.PiAvailableModels(t.Context(), ref)
	if err != nil || len(models) != 1 || !models[0].Images || !models[0].Reasoning {
		t.Fatalf("models %+v %v", models, err)
	}
	if err = r.PiSetModel(t.Context(), ref, "p", "m"); err != nil {
		t.Fatal(err)
	}
	if err = r.PiSetThinkingLevel(t.Context(), ref, "high"); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(os.Getenv("COVE_TEST_PI_STARTS"))
	if err != nil || strings.Count(string(b), "start") != 1 {
		t.Fatalf("starts %q %v", b, err)
	}
	r.CloseThread("t")
	r.piPool.mu.Lock()
	n := len(r.piPool.workers)
	r.piPool.mu.Unlock()
	if n != 0 {
		t.Fatalf("workers %d", n)
	}
}
func TestPiWorkerRunReuseAndCommands(t *testing.T) {
	bin, dir := piTestFixture(t)
	r := NewExecRunner()
	defer r.Close()
	req := RunRequest{Provider: ProviderPi, ThreadID: "t", WorktreePath: dir, SessionID: "s", Prompt: "hello"}
	for i := 0; i < 2; i++ {
		var events []Event
		h, err := r.startProvider(t.Context(), CLIStatus{Path: bin}, req, func(e Event) { events = append(events, e) })
		if err != nil {
			t.Fatal(err)
		}
		select {
		case <-h.Done():
		case <-time.After(3 * time.Second):
			t.Fatal("timeout")
		}
		var found bool
		for _, e := range events {
			if e.Kind == EventCommands && len(e.Commands) == 1 && e.Commands[0].SourceInfo.BaseDir == "/tmp/pkg" {
				found = true
			}
		}
		if !found {
			t.Fatalf("events %+v", events)
		}
	}
	b, _ := os.ReadFile(os.Getenv("COVE_TEST_PI_STARTS"))
	if strings.Count(string(b), "start") != 1 {
		t.Fatalf("starts %s", b)
	}
}
func TestPiWorkerIdleTTLAndLease(t *testing.T) {
	_, dir := piTestFixture(t)
	t.Setenv("COVE_PI_IDLE_TIMEOUT_MS", "40")
	r := NewExecRunner()
	defer r.Close()
	ref := PiSessionRef{ThreadID: "t", Workdir: dir}
	r.PiSetLease("t", true)
	if _, err := r.PiSessionState(t.Context(), ref); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	r.piPool.mu.Lock()
	n := len(r.piPool.workers)
	r.piPool.mu.Unlock()
	if n != 1 {
		t.Fatal("leased worker evicted")
	}
	r.PiSetLease("t", false)
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		r.piPool.mu.Lock()
		n = len(r.piPool.workers)
		r.piPool.mu.Unlock()
		if n == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("idle worker retained")
}
