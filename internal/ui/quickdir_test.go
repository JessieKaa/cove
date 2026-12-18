package coveui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cove/internal/config"
	"cove/internal/i18n"
)

func TestQuickDirPrecedence(t *testing.T) {
	a, _ := newHeadlessApp(false, "en")
	defer a.Close()
	home := canonicalTempDir(t)
	t.Setenv("HOME", home)
	// Go's os.UserHomeDir reads USERPROFILE on Windows.
	t.Setenv("USERPROFILE", home)
	a.QuickChatDir = " ~/default "
	th := &Thread{QuickDir: "~/snapshot", WorktreePath: "~/worktree"}
	check := func(want string) {
		t.Helper()
		if got := a.effectiveWorkDir(th); got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
	th.ImportedDir = new("")
	check("")
	th.ImportedDir = new("/imported")
	check("/imported")
	th.ImportedDir = nil
	check(expandHome("~/worktree"))
	th.WorktreePath = ""
	check(filepath.Join(home, "snapshot"))
	th.QuickDir = ""
	check(filepath.Join(home, "default"))
	a.QuickChatDir = ""
	check(home)
}

func TestQuickDirSnapshotsAndPersistence(t *testing.T) {
	a, _ := newHeadlessApp(false, "en")
	defer a.Close()
	a.clearDemoData()
	a.PrefsPath = filepath.Join(t.TempDir(), "preferences.json")
	first, second := t.TempDir(), t.TempDir()
	a.QuickChatDir = first
	create := func() *Thread {
		pane := a.focusedPane()
		tab := a.openBlankTabInMode(pane, NewSessionQuick)
		tab.NewPrompt = "hello"
		a.createThreadInTab(pane, tab)
		return a.threadByID(tab.ThreadID)
	}
	th := create()
	if th == nil || th.QuickDir != first || th.WorktreePath != "" || th.Workspace != WorkspaceQuick {
		t.Fatalf("bad quick thread: %+v", th)
	}
	a.QuickChatDir = second
	if got := a.effectiveWorkDir(th); got != first {
		t.Fatalf("snapshot changed: %s", got)
	}
	fork := a.forkThreadToNewTab(a.focusedPane(), th)
	handoff := a.handoffWorktreeToAgent(a.focusedPane(), th, ProviderClaude)
	if fork == nil || handoff == nil || fork.QuickDir != first || handoff.QuickDir != first {
		t.Fatal("quick directory not preserved by fork or handoff")
	}
	th2 := create()
	if th2 == nil || th2.QuickDir != second {
		t.Fatalf("new snapshot: %+v", th2)
	}
	a.QuickChatDir = filepath.Join(t.TempDir(), "missing")
	before := len(a.Threads)
	a.uiCtx = nil // Capture the toast without a live UI context.
	if got := create(); got != nil || len(a.Threads) != before || a.pendingToast == "" {
		t.Fatalf("invalid directory created thread or no toast: %+v", got)
	}
	a.QuickChatDir = "  " + second + "  "
	done := make(chan error, 1)
	a.savePreferencesAfter(func(err error) { done <- err })
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	p, err := config.Load(a.PrefsPath)
	if err != nil {
		t.Fatal(err)
	}
	if p.QuickChatDir != second {
		t.Fatalf("saved setting %q", p.QuickChatDir)
	}
	b, _ := newHeadlessApp(false, "en")
	defer b.Close()
	b.ApplyPreferences(a.PrefsPath, p)
	if b.QuickChatDir != second || b.threadByID(th.ID) == nil || b.threadByID(th.ID).QuickDir != first {
		t.Fatal("quick directories did not roundtrip")
	}
}

func TestQuickDirSettings(t *testing.T) {
	for _, locale := range []string{"en", "zh-Hans"} {
		for _, dark := range []bool{false, true} {
			t.Run(locale+map[bool]string{true: "-dark", false: "-light"}[dark], func(t *testing.T) {
				a, tester := newHeadlessApp(dark, locale)
				defer a.Close()
				a.SettingsSection = settingsSecChat
				a.ShowSettings = true
				a.Sync()
				tester.Frame()
				if !tester.HasText(i18n.T(locale, "settings.chat.quickDir")) {
					t.Fatal("missing setting")
				}
				if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
					theme := "light"
					if dark {
						theme = "dark"
					}
					savePNG(t, filepath.Join(dir, "cove-settings-quickdir-"+locale+"-"+theme+".png"), tester.Image())
				}
				dir := t.TempDir()
				if !a.setQuickChatDir("  "+dir+"  ") || a.QuickChatDir != dir {
					t.Fatal("valid dir rejected")
				}
				a.sig.quickChatDir.Set("relative")
				if a.setQuickChatDir("relative") || a.QuickChatDir != dir || a.sig.quickChatDir.Peek() != dir {
					t.Fatal("invalid dir accepted or draft not reset")
				}
				if !a.setQuickChatDir("") || strings.TrimSpace(a.QuickChatDir) != "" {
					t.Fatal("clear failed")
				}
			})
		}
	}
}
