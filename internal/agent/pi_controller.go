package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

var _ PiController = (*ExecRunner)(nil)

func (r *ExecRunner) piAcquire(ctx context.Context, ref PiSessionRef) (*piWorker, error) {
	if r == nil || r.piPool == nil {
		return nil, fmt.Errorf("Pi pool unavailable")
	}
	req := RunRequest{Provider: ProviderPi, ThreadID: ref.ThreadID, WorktreePath: ref.Workdir, SessionID: ref.SessionID, Model: ref.Model, Effort: ref.ThinkingLevel}
	bin := os.Getenv("COVE_PI_BINARY")
	var err error
	if bin == "" {
		bin, err = req.resolveCLI("pi")
		if err != nil {
			return nil, err
		}
	}
	return r.piPool.acquire(ctx, bin, req)
}
func (r *ExecRunner) piCall(ctx context.Context, ref PiSessionRef, method string, params map[string]any) (json.RawMessage, error) {
	w, err := r.piAcquire(ctx, ref)
	if err != nil {
		return nil, err
	}
	defer r.piPool.release(w)
	return w.call(ctx, method, params)
}
func (r *ExecRunner) PiSessionState(ctx context.Context, ref PiSessionRef) (PiSessionState, error) {
	raw, err := r.piCall(ctx, ref, "get_state", nil)
	if err != nil {
		return PiSessionState{}, err
	}
	return decodePiState(raw)
}
func (r *ExecRunner) PiAvailableModels(ctx context.Context, ref PiSessionRef) ([]PiModel, error) {
	raw, err := r.piCall(ctx, ref, "get_available_models", nil)
	if err == nil {
		var data struct {
			Models []struct {
				ID, Name, Provider       string
				ContextWindow, MaxTokens int
				Reasoning                bool
				Input                    []string
			} `json:"models"`
		}
		if e := json.Unmarshal(raw, &data); e == nil && data.Models != nil {
			out := make([]PiModel, 0, len(data.Models))
			for _, m := range data.Models {
				v := PiModel{ID: m.ID, Name: m.Name, Provider: m.Provider, ContextWindow: m.ContextWindow, MaxTokens: m.MaxTokens, Reasoning: m.Reasoning}
				for _, s := range m.Input {
					if s == "image" {
						v.Images = true
					}
				}
				out = append(out, v)
			}
			if len(out) > 0 {
				// Respect the user's enabledModels scope: never leak models
				// outside it (an empty result is handled by the caller's fallback).
				return filterPiModels(out, ref.Workdir), nil
			}
			return out, nil
		}
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	bin := os.Getenv("COVE_PI_BINARY")
	if bin == "" {
		bin, err = ResolveCLI("pi")
		if err != nil {
			return nil, err
		}
	}
	choices, err := FetchPiModels(ctx, bin, ref.Workdir)
	if err != nil {
		return nil, err
	}
	var out []PiModel
	for _, m := range choices {
		provider, id, ok := strings.Cut(m.ID, "/")
		if ok {
			out = append(out, PiModel{ID: id, Name: m.Label, Provider: provider, Reasoning: len(m.Efforts) > 0})
		}
	}
	return out, nil
}
func (r *ExecRunner) PiSetModel(ctx context.Context, ref PiSessionRef, provider, id string) error {
	_, err := r.piCall(ctx, ref, "set_model", map[string]any{"provider": provider, "modelId": id})
	return err
}
func (r *ExecRunner) PiSetThinkingLevel(ctx context.Context, ref PiSessionRef, level string) error {
	_, err := r.piCall(ctx, ref, "set_thinking_level", map[string]any{"level": level})
	return err
}
func (r *ExecRunner) PiRunAction(ctx context.Context, ref PiSessionRef, method string, params map[string]any) (string, error) {
	switch method {
	case "compact", "steer", "follow_up", "clear_queue", "new_session", "switch_session", "fork", "clone", "set_session_name", "get_session_stats", "get_messages", "get_entries", "get_tree", "export_html", "set_auto_compaction", "set_auto_retry", "abort_retry", "abort", "get_available_thinking_levels", "set_steering_mode", "set_follow_up_mode", "get_fork_messages", "get_last_assistant_text":
	default:
		return "", fmt.Errorf("unsupported Pi action %q", method)
	}
	switch method {
	case "new_session", "switch_session", "fork", "clone":
		return r.piChangeSession(ctx, ref, method, params)
	}
	raw, err := r.piCall(ctx, ref, method, params)
	return string(raw), err
}

// Identity-changing commands must not race with any other borrower. If the
// result or subsequent state is uncertain, never return the worker to the pool.
func (r *ExecRunner) piChangeSession(ctx context.Context, ref PiSessionRef, method string, params map[string]any) (string, error) {
	w, err := r.piAcquire(ctx, ref)
	if err != nil {
		return "", err
	}
	defer r.piPool.release(w)
	if err = r.piPool.beginTransition(w); err != nil {
		return "", err
	}
	safe := false
	defer func() {
		if !safe {
			r.piPool.remove(w)
			go w.close()
		}
	}()
	raw, err := w.call(ctx, method, params)
	if err != nil {
		return "", err
	}
	stateRaw, err := w.call(ctx, "get_state", nil)
	if err != nil {
		return string(raw), fmt.Errorf("Pi %s succeeded but session identity is unknown: %w", method, err)
	}
	state, err := decodePiState(stateRaw)
	if err != nil {
		return string(raw), fmt.Errorf("Pi %s: invalid session state: %w", method, err)
	}
	if err = r.piPool.rebind(w, state.SessionID); err != nil {
		return string(raw), err
	}
	safe = true
	// Pi's switch/fork responses normally omit the new ID. Include the
	// authoritative get_state value so callers can construct the next ref.
	var result map[string]json.RawMessage
	if json.Unmarshal(raw, &result) == nil && result != nil {
		id, _ := json.Marshal(state.SessionID)
		result["sessionId"] = id
		if encoded, e := json.Marshal(result); e == nil {
			return string(encoded), nil
		}
	}
	return string(raw), nil
}
func (r *ExecRunner) PiTouch(ref PiSessionRef) {
	if r != nil {
		r.piPool.touch(ref)
	}
}
func (r *ExecRunner) PiSetLease(id string, active bool) {
	if r != nil {
		r.piPool.lease(id, active)
	}
}
