package coveui

import (
	"slices"
	"testing"

	"cove/internal/agent"
)

func TestPiAdaptationSlashSources(t *testing.T) {
	a := &App{}
	th := &Thread{Provider: ProviderPi, AvailableCommands: []agent.SlashCommand{
		{Name: "template", Source: "prompt"},
		{Name: "ext", Source: "extension", SourceInfo: agent.CommandSourceInfo{Source: "builtin"}},
		{Name: "skill:example", Description: "description", Source: "skill", SourceInfo: agent.CommandSourceInfo{Origin: "npm:my-package"}},
	}}
	opts := a.slashCommandsForThread(nil, nil, th)
	groups := make([]int, len(opts))
	for i, opt := range opts {
		groups[i] = slashCommandGroup(opt)
	}
	if !slices.IsSorted(groups) {
		t.Fatalf("groups not ordered: %v", groups)
	}
	found := filterSlashCommands(opts, "/my-package")
	if len(found) != 1 || found[0].Name != "skill:example" || slashSourceLabel(found[0].SourceInfo) != "npm:my-package" {
		t.Fatalf("search: %+v", found)
	}
	old := []slashCommandOption{{Name: "one"}, {Name: "two"}}
	if slashCommandsGrouped(old) || len(filterSlashCommands(old, "/t")) != 1 {
		t.Fatal("legacy fallback")
	}
}

func TestPiAdaptationEvents(t *testing.T) {
	for _, dark := range []bool{false, true} {
		a, tester := newHeadlessApp(dark, "en")
		a.DisableLiveTerminal()
		th := a.activeThread()
		th.Provider = ProviderPi
		th.CustomTitle = "User title"
		tab := a.focusedPane().currentTab()
		msg := &Message{ID: "pi-adaptation"}
		event := func(m *agent.ExtensionUIMessage) {
			a.applyAgentEvent(th, msg, agent.Event{Kind: agent.EventExtensionUI, ExtensionUI: m}, nil, false)
		}
		event(&agent.ExtensionUIMessage{Method: "notify", Message: "hello"})
		event(&agent.ExtensionUIMessage{Method: "setStatus", StatusKey: "x", Text: "connected"})
		event(&agent.ExtensionUIMessage{Method: "setTitle", Title: "extension title"})
		event(&agent.ExtensionUIMessage{Method: "set_editor_text", Text: "draft"})
		if tab.ComposerInput != "draft" || th.CustomTitle != "User title" || th.piStatuses["x"] != "connected" {
			t.Fatal("extension state not applied")
		}
		event(&agent.ExtensionUIMessage{Method: "set_editor_text", Text: "overwrite"})
		if tab.ComposerInput != "draft" {
			t.Fatal("draft overwritten")
		}
		a.applyAgentEvent(th, msg, agent.Event{Kind: agent.EventPiState, PiState: &agent.PiSessionState{ModelName: "Test model", ThinkingLevel: "high", IsCompacting: true, PendingMessageCount: 2}}, nil, false)
		chips := a.piHeaderChips(th)
		if !slices.Contains(chips, "Test model") || !slices.Contains(chips, "connected") || !slices.Contains(chips, "Compacting") {
			t.Fatalf("chips: %v", chips)
		}
		a.markChat()
		_ = tester.Image()
		if !tester.HasText("Test model") {
			t.Fatal("model chip not rendered")
		}
		event(&agent.ExtensionUIMessage{Method: "setStatus", StatusKey: "x"})
		if _, ok := th.piStatuses["x"]; ok {
			t.Fatal("status not cleared")
		}
	}
}
