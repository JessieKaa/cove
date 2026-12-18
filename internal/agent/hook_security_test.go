package agent

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func hookRequest(t *testing.T, method, url, token, contentType, body string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if token != "" {
		req.Header.Set("X-Cove-Hook-Token", token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func TestHookServerRequiresCapabilityAndStrictProtocol(t *testing.T) {
	events := make(chan HookEvent, 4)
	hs, err := StartHookServer("0", func(ev HookEvent) { events <- ev })
	if err != nil {
		t.Fatal(err)
	}
	defer hs.Close()

	// Anonymous requests are rejected, including unknown routes.
	for _, url := range []string{hs.BaseURL() + "/hook/default", hs.BaseURL() + "/hook/unknown"} {
		resp := hookRequest(t, http.MethodPost, url, "", "application/json", `{"hook_event_name":"Notification","message":"x"}`)
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("anonymous %s status = %d, want 401", url, resp.StatusCode)
		}
	}

	ep, err := hs.Issue("thread-1", "run-1", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	// Wrong token, wrong Host/Origin/Content-Type.
	resp := hookRequest(t, http.MethodPost, ep.URL, "wrong", "application/json", `{"hook_event_name":"Notification"}`)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong token status = %d, want 401", resp.StatusCode)
	}
	req, _ := http.NewRequest(http.MethodPost, ep.URL, strings.NewReader(`{"hook_event_name":"Notification"}`))
	req.Host = "evil.example"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Cove-Hook-Token", ep.Token)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("wrong host status = %d, want 403", resp.StatusCode)
	}
	resp = hookRequest(t, http.MethodPost, ep.URL, ep.Token, "text/plain", `{"hook_event_name":"Notification"}`)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("wrong content type status = %d, want 415", resp.StatusCode)
	}

	// Malformed, missing event, duplicate keys, conflicting command fields must fail.
	badBodies := []string{
		`{`,
		`{"tool_name":"Bash","tool_input":{"command":"echo x"}}`,
		`{"hook_event_name":"PreToolUse","hook_event_name":"Stop"}`,
		`{"hook_event_name":"PreToolUse","tool_name":"Bash","command":"safe","tool_input":{"command":"unsafe"}}`,
		`{"hook_event_name":"PreToolUse","tool_name":"Bash"}`,
	}
	for _, body := range badBodies {
		resp = hookRequest(t, http.MethodPost, ep.URL, ep.Token, "application/json", body)
		data, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("bad payload %q status = %d body=%s, want 400", body, resp.StatusCode, string(data))
		}
	}

	// Non-blocking Notification is accepted but never returns an approval decision.
	resp = hookRequest(t, http.MethodPost, ep.URL, ep.Token, "application/json", `{"hook_event_name":"Notification","message":"hello"}`)
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || strings.Contains(string(body), "decision") || !strings.Contains(string(body), `"accepted":true`) {
		t.Fatalf("notification response = %d %s", resp.StatusCode, string(body))
	}
	select {
	case ev := <-events:
		if ev.ThreadID != "thread-1" || ev.RunID != "run-1" || ev.EventName != "Notification" {
			t.Fatalf("unexpected event: %+v", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("missing hook event")
	}
}

func TestHookServerBlocksWithoutAuthoritativeInput(t *testing.T) {
	hookCh := make(chan HookEvent, 1)
	hs, err := StartHookServer("0", func(ev HookEvent) { hookCh <- ev })
	if err != nil {
		t.Fatal(err)
	}
	defer hs.Close()
	ep, _ := hs.Issue("th-block", "run-block", time.Hour)
	go func() {
		resp := hookRequest(t, http.MethodPost, ep.URL+"?wait=1", ep.Token, "application/json",
			`{"hook_event_name":"PreToolUse","tool_name":"Bash","command":"echo hi","tool_input":{"command":"echo hi"}}`)
		resp.Body.Close()
	}()
	select {
	case ev := <-hookCh:
		if !ev.Blocking || ev.ApprovalID == "" || string(ev.ToolInput) != `{"command":"echo hi"}` || ev.InputDigest == "" {
			t.Fatalf("unexpected blocking event: %+v", ev)
		}
		if !hs.ResolveApproval(ev.ApprovalID, true) {
			t.Fatal("ResolveApproval failed")
		}
	case <-time.After(time.Second):
		t.Fatal("blocking hook not delivered")
	}
}

func TestHookServerTimeoutLimitAndRevoke(t *testing.T) {
	hs, err := StartHookServer("0", func(ev HookEvent) {})
	if err != nil {
		t.Fatal(err)
	}
	defer hs.Close()
	hs.approvalTTL = 50 * time.Millisecond
	ep, _ := hs.Issue("th-timeout", "run-timeout", time.Hour)
	start := time.Now()
	resp := hookRequest(t, http.MethodPost, ep.URL+"?wait=1", ep.Token, "application/json",
		`{"hook_event_name":"PreToolUse","tool_name":"Bash","tool_input":{"command":"echo hi"}}`)
	data, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(data), `"deny"`) || time.Since(start) > time.Second {
		t.Fatalf("timeout response = %q duration=%s, want deny promptly", string(data), time.Since(start))
	}
	hs.RevokeThread("th-timeout")
	resp = hookRequest(t, http.MethodPost, ep.URL, ep.Token, "application/json", `{"hook_event_name":"Notification"}`)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("revoked grant status=%d, want 401", resp.StatusCode)
	}
	hs.Close()

	blocked := make(chan HookEvent, 1)
	hs2, err := StartHookServer("0", func(ev HookEvent) { blocked <- ev })
	if err != nil {
		t.Fatal(err)
	}
	defer hs2.Close()
	hs2.maxPending = 1
	hs2.approvalTTL = 2 * time.Second
	first, _ := hs2.Issue("th-limit-1", "run-limit-1", time.Hour)
	done := make(chan struct{})
	go func() {
		resp := hookRequest(t, http.MethodPost, first.URL+"?wait=1", first.Token, "application/json",
			`{"hook_event_name":"PreToolUse","tool_name":"Bash","tool_input":{"command":"echo one"}}`)
		resp.Body.Close()
		close(done)
	}()
	select {
	case ev := <-blocked:
		hs2.ResolveApproval(ev.ApprovalID, false)
	case <-time.After(time.Second):
		t.Fatal("first blocking hook not delivered")
	}
	// Wait until pending slot is free after resolve, then occupy it again to test limit cleanup.
	<-done
	if len(hs2.pending) != 0 {
		t.Fatalf("pending approvals not cleaned: %d", len(hs2.pending))
	}
}
