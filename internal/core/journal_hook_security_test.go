package core

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"cove/internal/agent"
)

func TestJournalRunOmitsHookCredentials(t *testing.T) {
	req := agent.RunRequest{ThreadID: "thread", HookURL: "http://127.0.0.1:1234/hook/private-route", HookToken: "test-private-token"}
	run := newJournalRun(req, time.Now())
	for _, secret := range []string{req.HookURL, req.HookToken, "private-route"} {
		if strings.Contains(string(run.Request), secret) {
			t.Fatalf("journal request contains hook credential: %s", secret)
		}
	}
	var restored agent.RunRequest
	if err := json.Unmarshal(run.Request, &restored); err != nil {
		t.Fatal(err)
	}
	if restored.ThreadID != req.ThreadID || restored.HookURL != "" || restored.HookToken != "" {
		t.Fatalf("unexpected restored request: %+v", restored)
	}
	data, err := json.Marshal(req)
	if err != nil || strings.Contains(string(data), req.HookToken) {
		t.Fatalf("token serialized: %s, %v", data, err)
	}
}
