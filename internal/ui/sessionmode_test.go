package coveui

import (
	"os"
	"path/filepath"
	"testing"

	"cove/internal/config"
	"cove/internal/i18n"
)

func TestSessionModeMappingAndPersistence(t *testing.T) {
	for _, raw := range []string{"", "invalid", config.SessionModeWorktree} {
		if sessionModeFromPreference(raw) != NewSessionWorktree {
			t.Fatal(raw)
		}
	}
	for _, mode := range []NewSessionMode{NewSessionWorktree, NewSessionExistingWorktree, NewSessionMainRepo, NewSessionQuick} {
		if sessionModeFromPreference(sessionModePreference(mode)) != mode {
			t.Fatal(mode)
		}
	}
	a, _ := newHeadlessApp(false, "en")
	defer a.Close()
	path := filepath.Join(t.TempDir(), "prefs.json")
	a.ApplyPreferences(path, config.Preferences{DefaultSessionMode: config.SessionModeMain})
	if a.DefaultSessionMode != config.SessionModeMain {
		t.Fatal(a.DefaultSessionMode)
	}
	a.DefaultSessionMode = config.SessionModeQuick
	done := make(chan error, 1)
	a.savePreferencesAfter(func(err error) { done <- err })
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	p, err := config.Load(path)
	if err != nil || p.DefaultSessionMode != config.SessionModeQuick {
		t.Fatalf("prefs=%+v err=%v", p, err)
	}
}

func TestDefaultSessionModeResolution(t *testing.T) {
	a, _ := newHeadlessApp(false, "en")
	defer a.Close()
	a.clearDemoData()
	modes := []string{config.SessionModeWorktree, config.SessionModeExistingWorktree, config.SessionModeMain, config.SessionModeQuick}
	for _, pref := range modes {
		a.DefaultSessionMode = pref
		if tab := a.newBlankTab(); tab.NewSessionMode != NewSessionQuick || tab.TargetWorktreePath != "" {
			t.Fatalf("no repos %s: %+v", pref, tab)
		}
	}
	a.Repos = []Repo{{ID: "one", Path: t.TempDir(), Branches: []string{"main"}}, {ID: "two", Path: t.TempDir(), Branches: []string{"develop"}}}
	path := t.TempDir()
	a.Threads = []*Thread{{ID: "thread", RepoID: "one", Branch: "feature", BaseBranch: "main", WorktreePath: path, Workspace: WorkspaceWorktree}}
	for i, pref := range modes {
		a.DefaultSessionMode = pref
		tab := a.newBlankTab()
		if tab.NewSessionMode != NewSessionMode(i) {
			t.Fatalf("%s: %+v", pref, tab)
		}
		if i == 1 && (tab.TargetRepoID != "one" || tab.TargetWorktreePath != path) {
			t.Fatalf("target: %+v", tab)
		}
	}
	a.Threads[0].RepoID = "two"
	a.DefaultSessionMode = config.SessionModeExistingWorktree
	tab := a.newBlankTab()
	if tab.NewRepoIdx != 1 || tab.TargetRepoID != "two" || tab.TargetWorktreePath != path {
		t.Fatalf("second repo: %+v", tab)
	}
	a.syncExistingWorktreeTarget(tab, a.Repos[1])
	if tab.TargetWorktreePath != path {
		t.Fatal("target lost")
	}
	a.Threads = nil
	if tab := a.newBlankTab(); tab.NewSessionMode != NewSessionWorktree {
		t.Fatal(tab.NewSessionMode)
	}
	a.Repos[0].NonGit = true
	for _, pref := range modes {
		a.DefaultSessionMode = pref
		want := NewSessionMainRepo
		if pref == config.SessionModeQuick {
			want = NewSessionQuick
		}
		if tab := a.newBlankTab(); tab.NewSessionMode != want {
			t.Fatalf("folder %s: %v", pref, tab.NewSessionMode)
		}
	}
	a.DefaultSessionMode = config.SessionModeMain
	first := a.newBlankTab()
	a.DefaultSessionMode = config.SessionModeQuick
	if first.NewSessionMode != NewSessionMainRepo || a.newBlankTab().NewSessionMode != NewSessionQuick {
		t.Fatal("existing blank changed")
	}
	a.DefaultSessionMode = config.SessionModeMain
	if tab := a.openBlankTabInMode(a.focusedPane(), NewSessionQuick); tab.NewSessionMode != NewSessionQuick {
		t.Fatal("explicit mode ignored")
	}
}

func TestDefaultSessionModeSettings(t *testing.T) {
	for _, locale := range []string{"en", "zh-Hans"} {
		for _, dark := range []bool{false, true} {
			t.Run(locale+map[bool]string{false: "-light", true: "-dark"}[dark], func(t *testing.T) {
				a, tester := newHeadlessApp(dark, locale)
				defer a.Close()
				a.PrefsPath = filepath.Join(t.TempDir(), "prefs.json")
				a.ShowSettings = true
				a.SettingsSection = settingsSecGeneral
				a.Sync()
				tester.Frame()
				if !tester.HasText(i18n.T(locale, "settings.general.defaultSessionMode")) {
					t.Fatal("missing row")
				}
				if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
					savePNG(t, filepath.Join(dir, "cove-settings-mode-"+locale+map[bool]string{false: "-light", true: "-dark"}[dark]+".png"), tester.Image())
				}
				a.sig.settingsSearch.Set("existing")
				tester.Frame()
				if !tester.HasText(i18n.T(locale, "settings.general.defaultSessionMode")) {
					t.Fatal("search did not find row")
				}
				if err := tester.Click(i18n.T(locale, "blank.modeQuickChat")); err != nil {
					t.Fatal(err)
				}
				tester.Frame()
				if a.DefaultSessionMode != config.SessionModeQuick {
					t.Fatalf("mode: %s", a.DefaultSessionMode)
				}
				done := make(chan error, 1)
				a.savePreferencesAfter(func(err error) { done <- err })
				if err := <-done; err != nil {
					t.Fatal(err)
				}
				p, err := config.Load(a.PrefsPath)
				if err != nil || p.DefaultSessionMode != config.SessionModeQuick {
					t.Fatalf("prefs: %+v %v", p, err)
				}
			})
		}
	}
}
