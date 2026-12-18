package agent

import (
	"slices"
	"strings"
	"sync"
	"testing"
)

func TestHookCloseConcurrentResolve(t *testing.T) {
	s, err := StartHookServer("0", nil)
	if err != nil {
		t.Fatal(err)
	}
	ids := make([]string, 100)
	for i := range ids {
		ids[i] = string(rune(i + 1))
		s.pending[ids[i]] = &pendingApproval{id: ids[i], decision: make(chan bool, 1)}
	}
	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			s.ResolveApproval(id, true)
		}(id)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
}

func TestHookTokenEnvironment(t *testing.T) {
	req := RunRequest{Provider: ProviderClaude, HookURL: "http://127.0.0.1:1/hook/route", HookToken: "private-token", ThreadID: "thread"}
	cmd, err := newCLIProcess(req, "synthetic-cli", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(cmd.Env, "COVE_HOOK_TOKEN=private-token") {
		t.Fatal("missing hook token in process environment")
	}
	mapping := wslEnv("OTHER/p:COVE_HOOK_TOKEN/p", []string{"COVE_HOOK_TOKEN=private-token"})
	if strings.Count(mapping, "COVE_HOOK_TOKEN") != 1 {
		t.Fatalf("unexpected WSL mapping: %s", mapping)
	}
	if got := sanitizeDoubaoEnv([]string{"COVE_HOOK_TOKEN=private-token", "OTHER=ok"}); !slices.Equal(got, []string{"OTHER=ok"}) {
		t.Fatalf("Doubao environment: %v", got)
	}
}
