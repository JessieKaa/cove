package agent

import (
	"context"
	"encoding/json"
	"fmt"
)

func startPiPooled(ctx context.Context, pool *piWorkerPool, bin string, req RunRequest, emit func(Event)) (*RunHandle, error) {
	if emit == nil {
		emit = func(Event) {}
	}
	w, err := pool.acquire(ctx, bin, req)
	if err != nil {
		return nil, err
	}
	w.mu.Lock()
	if w.running {
		w.mu.Unlock()
		pool.release(w)
		return nil, fmt.Errorf("Pi session already running")
	}
	w.running = true
	w.mu.Unlock()
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	lines := make(chan string, 128)
	w.setSink(func(line string) {
		var frame struct {
			Type string `json:"type"`
		}
		if json.Unmarshal([]byte(line), &frame) == nil && frame.Type == "extension_ui_request" {
			handlePiDialog(runCtx, piLockedWriter{w}, []byte(line), emit)
			return
		}
		select {
		case lines <- line:
		case <-runCtx.Done():
		}
	})
	go func() {
		defer close(done)
		defer cancel()
		defer func() { w.setSink(nil); w.mu.Lock(); w.running = false; w.mu.Unlock(); pool.release(w) }()
		finish := Event{Kind: EventDone}
		stream := piStream{}
		fail := func(err error) {
			if runCtx.Err() != nil {
				finish.Outcome = TurnCancelled
			} else {
				finish.Outcome = TurnFailed
				emit(Event{Kind: EventError, Err: err.Error()})
			}
		}
		stateRaw, err := w.call(runCtx, "get_state", nil)
		if err != nil {
			fail(err)
			emit(finish)
			pool.remove(w)
			go w.close()
			return
		}
		state, err := decodePiState(stateRaw)
		if err == nil {
			emit(Event{Kind: EventPiState, PiState: &state})
			stream.sessionID = state.SessionID
			if req.RequireResume && state.SessionID != req.SessionID {
				fail(fmt.Errorf("Pi could not resume imported session"))
				emit(finish)
				return
			}
		}
		if raw, e := w.call(runCtx, "get_commands", nil); e == nil {
			var result struct {
				Commands []SlashCommand `json:"commands"`
			}
			if json.Unmarshal(raw, &result) == nil {
				var commands []SlashCommand
				for _, c := range result.Commands {
					if c.Name = slashCommandName(c.Name); c.Name != "" {
						commands = append(commands, c)
					}
				}
				emit(Event{Kind: EventCommands, Commands: commands})
				if unsupportedGoal(req, commands, emit) != nil {
					return
				}
			}
		}
		method := "prompt"
		params := map[string]any{"message": req.Prompt}
		if name, args := SplitSlashCommand(req.Prompt); name == "compact" && len(req.Images) == 0 {
			method = "compact"
			params = map[string]any{"customInstructions": args}
		}
		var images []map[string]any
		for _, path := range req.Images {
			mime, data, e := readPromptImage(path)
			if e != nil {
				fail(e)
				emit(finish)
				return
			}
			images = append(images, map[string]any{"type": "image", "mimeType": mime, "data": data})
		}
		if len(images) > 0 {
			params["images"] = images
		}
		// Process events concurrently with the command: an extension can ask a
		// question before sending its response.
		type answer struct {
			raw json.RawMessage
			err error
		}
		response := make(chan answer, 1)
		go func() { raw, e := w.call(runCtx, method, params); response <- answer{raw, e} }()
		accepted := false
		legacy := false
		ended := false
		settled := false
		for {
			select {
			case a := <-response:
				if a.err != nil {
					fail(a.err)
					emit(finish)
					if runCtx.Err() != nil {
						pool.remove(w)
						go w.close()
					}
					return
				}
				accepted = true
				if method == "compact" {
					emit(Event{Kind: EventStatus, StatusKey: "chat.statusContextCompacted"})
					emit(finish)
					return
				}
				var data struct {
					Disposition string `json:"disposition"`
				}
				_ = json.Unmarshal(a.raw, &data)
				legacy = data.Disposition == ""
				if data.Disposition == "handled" || settled || (legacy && ended) {
					stream.finish(finish, emit)
					return
				}
			case line := <-lines:
				var f struct {
					Type      string `json:"type"`
					WillRetry bool   `json:"willRetry"`
					Level     string `json:"level"`
					Name      string `json:"name"`
				}
				if json.Unmarshal([]byte(line), &f) != nil {
					continue
				}
				if f.Type == "extension_ui_request" {
					handlePiDialog(runCtx, piLockedWriter{w}, []byte(line), emit)
					continue
				}
				stream.parse(line, emit)
				if f.Type == "thinking_level_changed" {
					state.ThinkingLevel = f.Level
					copy := state
					emit(Event{Kind: EventPiState, PiState: &copy})
				}
				if f.Type == "session_info_changed" {
					state.SessionName = f.Name
					copy := state
					emit(Event{Kind: EventPiState, PiState: &copy})
				}
				if f.Type == "agent_end" && !f.WillRetry {
					ended = true
				}
				if f.Type == "agent_settled" {
					settled = true
				}
				if accepted && (settled || (legacy && ended)) {
					stream.finish(finish, emit)
					return
				}
			case <-runCtx.Done():
				finish.Outcome = TurnCancelled
				emit(finish)
				pool.remove(w)
				go w.close()
				return
			case <-w.done:
				fail(fmt.Errorf("Pi exited before completing the prompt"))
				emit(finish)
				return
			}
		}
	}()
	return NewRunHandle(cancel, done), nil
}
