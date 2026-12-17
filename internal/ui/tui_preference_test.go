package coveui

import (
	"context"
	"path/filepath"
	"testing"

	"cove/internal/agent"
	"cove/internal/config"
	"github.com/egoist/mygo/plugins/terminal"
)

func TestSessionTUIPreference(t *testing.T) {
	app, tester := newHeadlessApp(false, "en")
	defer app.Close()
	if !app.TUIEnabled {
		t.Fatal("TUI should default on")
	}
	if _, ok := tester.Find("TUI"); !ok {
		t.Fatal("TUI entry missing by default")
	}
	tab := app.Panes[0].Tabs[0]
	tab.ViewMode = 1
	tab.ensureViewModeSig().Set(1)
	th := app.Threads[0]
	canceled := false
	th.cancelTUIStart = func() { canceled = true }
	app.setTUIEnabled(false)
	tester.Frame()
	if !canceled || th.cancelTUIStart != nil || tab.ViewMode != 0 || tab.viewModeSig.Peek() != 0 {
		t.Fatal("TUI state not cleaned up")
	}
	if _, ok := tester.Find("TUI"); ok {
		t.Fatal("TUI entry visible while disabled")
	}
	called := false
	app.openAgentTerminal = func(string, []string, []string) (*terminal.Terminal, error) { called = true; return nil, nil }
	th.tuiUsed = false
	app.ensureAgentTUI(th, true)
	if called || th.tuiUsed {
		t.Fatal("disabled TUI attempted to start")
	}
	app.setTUIEnabled(true)
	tester.Frame()
	if _, ok := tester.Find("TUI"); !ok {
		t.Fatal("TUI entry not restored")
	}
	if tab.ViewMode != 0 {
		t.Fatal("re-enabling must not restore TUI view")
	}
}

func TestSessionTUIDisableCapturesTranscript(t *testing.T) {
	app, tester := newHeadlessApp(false, "en")
	defer app.Close()
	th := app.activeThread()
	th.IsDemo = false
	th.SessionID = "synthetic-session"
	th.tuiUsed = true
	th.Messages = nil
	app.loadSessionTranscript = func(ctx context.Context, req agent.SessionHistoryRequest) (agent.SessionTranscript, error) {
		return agent.SessionTranscript{SessionID: req.SessionID, Turns: []agent.SessionTurn{{IsUser: true, Text: "from terminal"}}}, nil
	}
	app.setTUIEnabled(false)
	frameUntil(t, tester, "final TUI transcript", func() bool { return len(th.Messages) > 0 })
	if th.Messages[0].Text != "from terminal" || th.SessionID != "synthetic-session" {
		t.Fatal("terminal history or session ID lost")
	}
}

func TestSessionTUIWorktreeAndGoalEntries(t *testing.T) {
	app, tester := newHeadlessApp(false, "en")
	defer app.Close()
	th := app.activeThread()
	th.goalFallback = "/goal test"
	app.Sync()
	tester.Frame()
	if _, ok := tester.Find("Open in TUI"); !ok {
		t.Fatal("goal entry missing")
	}
	app.setTUIEnabled(false)
	tester.Frame()
	if _, ok := tester.Find("Open in TUI"); ok {
		t.Fatal("goal entry visible while disabled")
	}
	app.openNewWorktreeModal(app.Repos[0])
	app.Sync()
	tester.Frame()
	if _, ok := tester.Find("Open in Terminal"); ok {
		t.Fatal("worktree TUI entry visible while disabled")
	}
	app.setTUIEnabled(true)
	tester.Frame()
	if _, ok := tester.Find("Open in Terminal"); !ok {
		t.Fatal("worktree TUI entry not restored")
	}
}

func TestSessionTUISettingsSwitch(t *testing.T) {
	app, tester := newHeadlessApp(false, "en")
	defer app.Close()
	app.ShowSettings = true
	app.SettingsSection = settingsSecChat
	app.Sync()
	tester.Frame()
	if app.sig.tuiEnabled == nil || !app.sig.tuiEnabled.Peek() {
		t.Fatal("switch is not on")
	}
	if err := tester.Click("Toggle Enable TUI / interactive CLI mode"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if app.TUIEnabled || app.sig.tuiEnabled.Peek() {
		t.Fatal("switch is not off")
	}
	if err := tester.Click("Toggle Enable TUI / interactive CLI mode"); err != nil {
		t.Fatal(err)
	}
	if !app.TUIEnabled {
		t.Fatal("switch did not re-enable TUI")
	}
}

func TestSessionTUIPreferencePersistence(t *testing.T) {
	app := NewApp()
	app.DisableLiveTerminal()
	defer app.Close()
	app.PrefsPath = filepath.Join(t.TempDir(), "prefs.json")
	app.setTUIEnabled(false)
	done := make(chan error, 1)
	app.savePreferencesAfter(func(err error) { done <- err })
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	p, err := config.Load(app.PrefsPath)
	if err != nil {
		t.Fatal(err)
	}
	if p.TUIOn() {
		t.Fatal("disabled preference not persisted")
	}
	restored := NewApp()
	restored.DisableLiveTerminal()
	defer restored.Close()
	restored.ApplyPreferences("", p)
	if restored.TUIEnabled {
		t.Fatal("disabled preference not applied")
	}
}

func TestSessionTUIDisabledWorktreeSubmit(t *testing.T) {
	app := NewApp()
	app.DisableLiveTerminal()
	defer app.Close()
	app.setTUIEnabled(false)
	repo := app.Repos[0]
	repo.IsDemo = true
	app.openNewWorktreeModal(repo)
	app.submitNewWorktreeModal(repo, true)
	if app.activeTab().ViewMode != 0 || app.activeThread().tuiUsed {
		t.Fatal("disabled worktree submit started TUI")
	}
}
