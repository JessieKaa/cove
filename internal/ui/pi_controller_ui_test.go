package coveui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"cove/internal/agent"
)

type piUIFake struct {
	mu      sync.Mutex
	calls   []string
	servers []agent.PiMCPServer
	err     error
	block   chan struct{}
}

func (f *piUIFake) record(s string) { f.mu.Lock(); defer f.mu.Unlock(); f.calls = append(f.calls, s) }
func (f *piUIFake) has(s string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, v := range f.calls {
		if v == s {
			return true
		}
	}
	return false
}
func (f *piUIFake) Start(context.Context, agent.RunRequest, func(agent.Event)) (*agent.RunHandle, error) {
	return nil, errors.New("not used")
}
func (f *piUIFake) PiSessionState(context.Context, agent.PiSessionRef) (agent.PiSessionState, error) {
	return agent.PiSessionState{}, nil
}
func (f *piUIFake) PiAvailableModels(context.Context, agent.PiSessionRef) ([]agent.PiModel, error) {
	f.record("models")
	return []agent.PiModel{{Provider: "test", ID: "model", Name: "Model", Reasoning: true}}, nil
}
func (f *piUIFake) PiSetModel(_ context.Context, _ agent.PiSessionRef, p, id string) error {
	f.record("model:" + p + "/" + id)
	return nil
}
func (f *piUIFake) PiSetThinkingLevel(_ context.Context, _ agent.PiSessionRef, level string) error {
	f.record("thinking:" + level)
	return nil
}
func (f *piUIFake) PiRunAction(_ context.Context, _ agent.PiSessionRef, method string, _ map[string]any) (string, error) {
	f.record(method)
	return "{}", nil
}
func (f *piUIFake) PiMCPServers(ctx context.Context, _ string, live bool) ([]agent.PiMCPServer, error) {
	f.record(fmt.Sprintf("servers:%v", live))
	if f.block != nil {
		select {
		case <-f.block:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return f.servers, f.err
}
func (f *piUIFake) PiMCPAction(_ context.Context, _ string, args ...string) (string, error) {
	f.record(strings.Join(args, ":"))
	return "", nil
}
func (f *piUIFake) PiTouch(agent.PiSessionRef) { f.record("touch") }
func (f *piUIFake) PiSetLease(id string, active bool) {
	f.record(fmt.Sprintf("lease:%s:%v", id, active))
}

func TestPiControllerModelAndSessionUI(t *testing.T) {
	for _, dark := range []bool{false, true} {
		a, tester := newHeadlessApp(dark, "en")
		f := &piUIFake{}
		a.Runner = f
		th := a.activeThread()
		th.Provider = ProviderPi
		th.CustomTitle = "custom"
		a.syncPiLease()
		if !f.has("lease:" + th.ID + ":true") {
			t.Fatal("lease not set")
		}
		a.loadPiModels(th)
		frameUntil(t, tester, "models", func() bool { return len(th.piModels) > 0 })
		if len(piModelChoices(th.piModels)[0].Efforts) == 0 {
			t.Fatal("thinking levels missing")
		}
		pane := a.focusedPane()
		a.ModelPicker.PaneID, a.ModelPicker.TabID = pane.ID, pane.currentTab().ID
		a.applyPickedModel(ProviderPi, "test/model", "high")
		if th.ModelID != "test/model" || th.Effort != "high" {
			t.Fatal("selection not applied")
		}
		frameUntil(t, tester, "model and thinking", func() bool { return f.has("model:test/model") && f.has("thinking:high") })
		a.piSessionAction(th, "set_session_name", "name")
		frameUntil(t, tester, "session name", func() bool { return th.piTitle == "name" })
		if th.CustomTitle != "custom" {
			t.Fatal("custom title overwritten")
		}
		th.piStatuses = map[string]string{"a": "A", "b": "B", "c": "C", "d": "D", "e": "E"}
		if len(a.piHeaderChips(th)) > 5 {
			t.Fatal("too many chips")
		}
		a.openBlankTab(a.focusedPane())
		if !f.has("lease:" + th.ID + ":false") {
			t.Fatal("lease not released")
		}
	}
}

func TestPiControllerMCPUI(t *testing.T) {
	for _, dark := range []bool{false, true} {
		a, tester := newHeadlessApp(dark, "en")
		f := &piUIFake{servers: []agent.PiMCPServer{{Name: "demo", Enabled: true, State: "connected", Tools: []string{"alpha", "beta"}}}}
		a.Runner = f
		a.activeThread().Provider = ProviderPi
		a.SettingsSection = settingsSecChat
		a.ShowSettings = true
		a.Sync()
		tester.Frame()
		if err := tester.Click("Open MCP"); err != nil {
			t.Fatal(err)
		}
		frameUntil(t, tester, "configured servers", func() bool { return a.piMCP.loaded })
		if !f.has("servers:false") || !tester.HasText("demo · connected · Enabled") {
			t.Fatal("configured server missing")
		}
		if err := tester.Click("Tools: 2"); err != nil {
			t.Fatal(err)
		}
		if !tester.HasText("alpha") {
			t.Fatal("tools not expanded")
		}
		a.piMCP.search.Set("beta")
		tester.Frame()
		if tester.HasText("alpha") || !tester.HasText("beta") {
			t.Fatal("tool search did not filter")
		}
		if err := tester.Click("Check live status"); err != nil {
			t.Fatal(err)
		}
		frameUntil(t, tester, "live refresh", func() bool { return f.has("servers:true") && !a.piMCP.loading })
		if err := tester.Click("Remove"); err != nil {
			t.Fatal(err)
		}
		if f.has("remove:demo") {
			t.Fatal("action ran without confirmation")
		}
		if err := tester.Click("Confirm"); err != nil {
			t.Fatal(err)
		}
		frameUntil(t, tester, "remove", func() bool { return f.has("remove:demo") })
	}
}

func TestPiControllerMCPManyTools(t *testing.T) {
	a, tester := newHeadlessApp(false, "en")
	tools := make([]string, 234)
	for i := range tools {
		tools[i] = fmt.Sprintf("tool-%03d", i)
	}
	f := &piUIFake{servers: []agent.PiMCPServer{{Name: "large", Tools: tools}}}
	a.Runner = f
	a.activeThread().Provider = ProviderPi
	a.ShowSettings = true
	a.SettingsSection = settingsSecChat
	a.Sync()
	tester.Frame()
	if err := tester.Click("Open MCP"); err != nil {
		t.Fatal(err)
	}
	frameUntil(t, tester, "servers", func() bool { return a.piMCP.loaded })
	if err := tester.Click("Tools: 234"); err != nil {
		t.Fatal(err)
	}
	if !tester.HasText("tool-000") || tester.HasText("tool-233") {
		t.Fatal("large tool list was not bounded")
	}
	a.piMCP.search.Set("tool-233")
	tester.Frame()
	if !tester.HasText("tool-233") || tester.HasText("tool-000") {
		t.Fatal("large tool search failed")
	}
}

func TestPiControllerMCPLoadingEmptyError(t *testing.T) {
	for _, bad := range []bool{false, true} {
		a, tester := newHeadlessApp(false, "en")
		f := &piUIFake{block: make(chan struct{})}
		if bad {
			f.err = errors.New("synthetic failure")
		}
		a.Runner = f
		a.activeThread().Provider = ProviderPi
		a.ShowSettings = true
		a.SettingsSection = settingsSecChat
		a.Sync()
		tester.Frame()
		if err := tester.Click("Open MCP"); err != nil {
			t.Fatal(err)
		}
		if !a.piMCP.loading {
			t.Fatal("expected loading")
		}
		frameUntil(t, tester, "request", func() bool { return f.has("servers:false") })
		close(f.block)
		frameUntil(t, tester, "completion", func() bool { return !a.piMCP.loading })
		if bad {
			if !tester.HasText("synthetic failure") {
				t.Fatal("error missing")
			}
		} else if !tester.HasText("No MCP servers configured.") {
			t.Fatal("empty state missing")
		}
	}
}

func TestPiControllerNotificationLevels(t *testing.T) {
	a := &App{}
	th := &Thread{Provider: ProviderPi}
	for _, level := range []string{"info", "warning", "error"} {
		a.applyPiExtensionUI(th, &agent.ExtensionUIMessage{Method: "notify", Level: level, Message: "notice"})
		if th.piNoticeLevel != level || th.piNotice != "notice" {
			t.Fatal(level)
		}
	}
}
