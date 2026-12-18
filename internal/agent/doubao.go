package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// ResolveDoubaoBinary prefers the native runtime over the npm launcher.
func ResolveDoubaoBinary() (string, error) {
	return resolveDoubaoBinary(runtime.GOOS, os.Getenv, exec.LookPath)
}

func resolveDoubaoBinary(goos string, getenv func(string) string, lookPath func(string) (string, error)) (string, error) {
	for _, key := range []string{"COVE_DOUBAO_BINARY", "DOUBAO_ACP_CLI_EXE"} {
		if path := strings.TrimSpace(getenv(key)); path != "" {
			if isDoubaoExecutable(path, goos) {
				return path, nil
			}
			return "", fmt.Errorf("%s points to an unavailable executable", key)
		}
	}
	home := getenv("HOME")
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	var root, bin string
	switch goos {
	case "linux":
		root = getenv("XDG_DATA_HOME")
		if root == "" {
			root = filepath.Join(home, ".local", "share")
		}
		bin = "doubao"
	case "darwin":
		root = filepath.Join(home, "Library", "Application Support")
		bin = "doubao"
	case "windows":
		root = getenv("LOCALAPPDATA")
		bin = "doubao.exe"
	}
	if root != "" && bin != "" {
		path := filepath.Join(root, "doubao_cli", "app", "current", bin)
		if isDoubaoExecutable(path, goos) {
			return path, nil
		}
	}
	return lookPath("doubao")
}
func isDoubaoExecutable(path, goos string) bool {
	st, err := os.Stat(path)
	return err == nil && st.Mode().IsRegular() && (goos == "windows" || st.Mode().Perm()&0111 != 0)
}

func sanitizeDoubaoEnv(env []string) []string {
	banned := map[string]bool{"COVE_HOOK_URL": true, "COVE_HOOK_TOKEN": true, "COVE_THREAD_ID": true, "ORCA_AGENT_SESSION_ID": true, "ORCA_TERMINAL_HANDLE": true, "ORCA_BOT_TOOLS_TOKEN": true, "ORCA_MCP_TOKEN": true, "ORCA_AGENT_SESSION_SPAWN_TOKEN": true, "ORCA_AGENT_SESSION_TOOL_TOKEN": true}
	out := make([]string, 0, len(env))
	for _, v := range env {
		key, _, _ := strings.Cut(v, "=")
		if !banned[strings.ToUpper(key)] {
			out = append(out, v)
		}
	}
	return out
}

// ParseDoubaoModels parses the result record of model list --json.
// The default model is placed first while retaining its real ID.
func ParseDoubaoModels(data []byte) []ModelChoice {
	var result []ModelChoice
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 4096), 4<<20)
	for scanner.Scan() {
		var record struct {
			Type    string `json:"type"`
			IsError bool   `json:"is_error"`
			Result  struct {
				Type   string `json:"type"`
				Models []struct {
					ID            string   `json:"id"`
					Name          string   `json:"name"`
					Default       bool     `json:"is_default"`
					Efforts       []string `json:"efforts"`
					DefaultEffort string   `json:"default_effort"`
				} `json:"models"`
			} `json:"result"`
		}
		if json.Unmarshal(scanner.Bytes(), &record) != nil || record.Type != "result" || record.IsError || record.Result.Type != "model_list" {
			continue
		}
		result = nil
		for _, m := range record.Result.Models {
			if m.ID == "" {
				continue
			}
			choice := ModelChoice{ID: m.ID, Label: m.Name, IconKind: "doubao", DefaultEffort: m.DefaultEffort}
			if choice.Label == "" {
				choice.Label = m.ID
			}
			for _, e := range m.Efforts {
				choice.Efforts = append(choice.Efforts, EffortOption{Level: e, Label: EffortDisplayLabel(e)})
			}
			if m.Default {
				result = append([]ModelChoice{choice}, result...)
			} else {
				result = append(result, choice)
			}
		}
	}
	return result
}
func recoverDoubaoPrompt(ctx context.Context, provider Provider, sid, cwd string, params map[string]any, resp acpMessage, err error, call func(context.Context, string, any) (acpMessage, error)) (acpMessage, error) {
	if provider != ProviderDoubao || !doubaoSessionMissing(resp, err) || ctx.Err() != nil {
		return resp, err
	}
	loaded, loadErr := call(ctx, "session/load", map[string]any{"sessionId": sid, "cwd": cwd, "mcpServers": []any{}})
	if loadErr != nil || loaded.Error != nil {
		return resp, err
	}
	return call(ctx, "session/prompt", params)
}

func doubaoSessionMissing(resp acpMessage, err error) bool {
	if resp.Error != nil && resp.Error.Code == -32002 {
		return true
	}
	msg := ""
	if resp.Error != nil {
		msg = resp.Error.Message
	}
	if err != nil {
		msg += " " + err.Error()
	}
	msg = strings.ToLower(msg)
	return strings.Contains(msg, "resource not found") || strings.Contains(msg, "sessionnotfound")
}
func isDoubaoModelError(err error) bool {
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unknown model") || (strings.Contains(msg, "model") && (strings.Contains(msg, "invalid") || strings.Contains(msg, "unsupported") || strings.Contains(msg, "unavailable")))
}

// clampDoubaoEffort chooses the nearest lower tier, otherwise the current value.
func clampDoubaoEffort(request string, opt acpConfigOptionEntry) string {
	if opt.ID == "" || opt.isBoolean() || len(opt.allOptions()) == 0 {
		return ""
	}
	if opt.acceptsValue(request) {
		return request
	}
	order := []string{"none", "minimal", "low", "medium", "high", "xhigh", "max"}
	rank := -1
	for i, v := range order {
		if v == request {
			rank = i
			break
		}
	}
	for i := rank - 1; i >= 0; i-- {
		if opt.acceptsValue(order[i]) {
			return order[i]
		}
	}
	if current := opt.value(); current != "" && opt.acceptsValue(current) {
		return current
	}
	return ""
}
func fetchDoubaoModels(ctx context.Context, bin, dir string) []ModelChoice {
	fallback := DefaultModels(ProviderDoubao)
	if bin == "" {
		var err error
		bin, err = ResolveDoubaoBinary()
		if err != nil {
			return fallback
		}
	}
	cmd := exec.CommandContext(ctx, bin, "model", "list", "--json")
	cmd.Dir = dir
	cmd.Env = sanitizeDoubaoEnv(os.Environ())
	out, err := cmd.Output()
	if err != nil {
		return fallback
	}
	models := ParseDoubaoModels(out)
	if len(models) == 0 {
		return fallback
	}
	return models
}
