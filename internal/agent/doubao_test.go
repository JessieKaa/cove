package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestDoubaoRuntimeBasics(t *testing.T) {
	if BinaryName(ProviderDoubao) != "doubao" || !supportsACPCLISessions(ProviderDoubao) {
		t.Fatal("not registered")
	}
	cfg := acpCLIConfig(RunRequest{Provider: ProviderDoubao})
	if strings.Join(cfg.Args, " ") != "acp serve" {
		t.Fatal(cfg.Args)
	}
	for input, want := range map[PermissionMode]PermissionMode{"ask": ModeDoubaoDefault, "workspace-write": ModeDoubaoAuto, "readonly": ModeDoubaoPlan, "yolo": ModeDoubaoBypass} {
		if got := NormalizePermissionMode(ProviderDoubao, input); got != want {
			t.Fatalf("%s: %s", input, got)
		}
	}
	if IsAutoApproveMode(ProviderDoubao, ModeDoubaoAuto) || !IsAutoApproveMode(ProviderDoubao, ModeDoubaoBypass) {
		t.Fatal("approval")
	}
	spec, err := BuildInteractiveCommand(RunRequest{Provider: ProviderDoubao, SessionID: "uuid", Model: "m", Effort: "high", Mode: ModeDoubaoPlan}, false)
	if err != nil || len(spec.Command) != 1 || spec.Display != "doubao" {
		t.Fatalf("%+v %v", spec, err)
	}
	env := sanitizeDoubaoEnv([]string{"PATH=x", "COVE_THREAD_ID=x", "ORCA_MCP_TOKEN=x"})
	if strings.Join(env, ",") != "PATH=x" {
		t.Fatal(env)
	}
}
func TestDoubaoModelList(t *testing.T) {
	input := []byte("progress\n{\"type\":\"result\",\"result\":{\"type\":\"model_list\",\"models\":[{\"id\":\"x\",\"name\":\"X\"},{\"id\":\"9\",\"name\":\"Auto\",\"is_default\":true,\"efforts\":[\"none\",\"max\"],\"default_effort\":\"none\"}]}}\n")
	models := ParseDoubaoModels(input)
	if len(models) != 2 || models[0].ID != "9" || len(models[0].Efforts) != 2 || models[0].DefaultEffort != "none" {
		t.Fatal(models)
	}
	got, err := fetchACPCLIModels(context.Background(), ProviderDoubao, filepath.Join(t.TempDir(), "missing"), "")
	if err != nil || len(got) != 1 || got[0].ID != "" {
		t.Fatalf("%v %v", got, err)
	}
}
func TestDoubaoResolveAndAuth(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "doubao")
	if err := os.WriteFile(bin, []byte("fake"), 0700); err != nil {
		t.Fatal(err)
	}
	path, err := resolveDoubaoBinary(runtime.GOOS, func(k string) string {
		if k == "COVE_DOUBAO_BINARY" {
			return bin
		}
		return ""
	}, func(string) (string, error) { t.Fatal("unexpected PATH"); return "", nil })
	if err != nil || path != bin {
		t.Fatal(path, err)
	}
	for text, want := range map[string]DoubaoAuthState{"登录成功，账号已通过验证\n用户 ID：123": DoubaoAuthOK, "尚未登录": DoubaoAuthFailed, "not logged in": DoubaoAuthFailed, "logged in but timeout": DoubaoAuthUnknown} {
		if got := parseDoubaoAuthStatus(text); got.State != want {
			t.Fatalf("%q: %+v", text, got)
		}
	}
	if id := parseDoubaoAuthStatus("用户 ID：123").UserID; id != "123" {
		t.Fatal(id)
	}
}
func TestDoubaoQRValidation(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "source.png")
	dst := filepath.Join(dir, "copy.png")
	os.WriteFile(src, []byte("bad"), 0600)
	if copyDoubaoQR(src, dst) == nil {
		t.Fatal("accepted invalid PNG")
	}
	os.WriteFile(src, []byte{137, 80, 78, 71, 13, 10, 26, 10}, 0600)
	if err := copyDoubaoQR(src, dst); err != nil {
		t.Fatal(err)
	}
}
func TestDoubaoConfigure(t *testing.T) {
	var session acpSessionResult
	err := json.Unmarshal([]byte(`{"sessionId":"s","configOptions":[{"id":"_permissions","category":"mode","options":[{"value":"plan"}]},{"id":"model","category":"model","options":[{"value":"old"}]},{"id":"effort","category":"thought_level","currentValue":"medium","options":[{"value":"low"},{"value":"medium"}]}]}`), &session)
	if err != nil {
		t.Fatal(err)
	}
	var calls []string
	rpc := func(_ context.Context, method string, params any) (acpMessage, error) {
		p := params.(map[string]any)
		if method == "session/set_mode" {
			calls = append(calls, method+":"+p["modeId"].(string))
			return acpMessage{}, nil
		}
		calls = append(calls, method+":"+p["configId"].(string)+"="+p["value"].(string))
		if p["configId"] == "model" {
			return acpMessage{Error: &acpRPCError{Message: "Unknown model"}}, nil
		}
		return acpMessage{}, nil
	}
	err = configureACPSession(context.Background(), rpc, &session, "doubao", "plan", RunRequest{Provider: ProviderDoubao, Mode: ModeDoubaoPlan, Model: "missing", Effort: "high"})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(calls, ","); got != "session/set_mode:plan,session/set_config_option:model=missing,session/set_config_option:effort=medium" {
		t.Fatal(got)
	}
}

func TestDoubaoLoginLifecycle(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "doubao")
	qr := filepath.Join(dir, "qr.png")
	if err := os.WriteFile(qr, []byte{137, 80, 78, 71, 13, 10, 26, 10}, 0600); err != nil {
		t.Fatal(err)
	}
	script := fmt.Sprintf("#!/bin/sh\ncase \"$1\" in\nlogin) echo '%s'; sleep 0.1 ;;\nauth) echo 'logged in'; echo 'User ID: 123' ;;\nlogout) exit 0 ;;\nesac\n", qr)
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	p, err := StartDoubaoLogin(context.Background(), bin)
	if err != nil {
		t.Fatal(err)
	}
	st := p.Wait()
	if st.State != DoubaoLoginSignedIn || st.UserID != "123" || st.QRPath != "" {
		t.Fatalf("%+v", st)
	}
	p.Close()
	if err := LogoutDoubao(context.Background(), bin); err != nil {
		t.Fatal(err)
	}
}

func TestDoubaoRecovery(t *testing.T) {
	original := acpMessage{Error: &acpRPCError{Code: -32002, Message: "Resource not found"}}
	for _, tc := range []struct {
		provider Provider
		fail     bool
		want     string
		count    int
	}{{ProviderDoubao, false, "ok", 2}, {ProviderDoubao, true, "Resource not found", 1}, {ProviderQwen, false, "Resource not found", 0}} {
		count := 0
		params := map[string]any{"sessionId": "s", "prompt": "original"}
		call := func(_ context.Context, method string, p any) (acpMessage, error) {
			count++
			if count == 1 {
				if method != "session/load" || p.(map[string]any)["cwd"] != "/work" {
					t.Fatal(method, p)
				}
				if tc.fail {
					return acpMessage{Error: &acpRPCError{Message: "load failed"}}, nil
				}
				return acpMessage{}, nil
			}
			if method != "session/prompt" || p.(map[string]any)["prompt"] != "original" {
				t.Fatal(method, p)
			}
			return acpMessage{Error: &acpRPCError{Message: "ok"}}, nil
		}
		got, err := recoverDoubaoPrompt(context.Background(), tc.provider, "s", "/work", params, original, nil, call)
		if err != nil || got.Error == nil || got.Error.Message != tc.want || count != tc.count {
			t.Fatalf("%+v %v %d", got, err, count)
		}
	}
}

func TestDoubaoSessionMissing(t *testing.T) {
	if !doubaoSessionMissing(acpMessage{Error: &acpRPCError{Code: -32002}}, nil) || !doubaoSessionMissing(acpMessage{Error: &acpRPCError{Message: "sessionNotFound"}}, nil) || doubaoSessionMissing(acpMessage{}, nil) {
		t.Fatal("bad classification")
	}
}
