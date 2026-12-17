package config

import (
	"path/filepath"
	"testing"
)

func TestNormalizeSessionMode(t *testing.T) {
	cases := map[string]string{
		"":                    SessionModeWorktree,
		"  ":                  SessionModeWorktree,
		"worktree":            SessionModeWorktree,
		"new_worktree":        SessionModeWorktree,
		"new-worktree":        SessionModeWorktree,
		"new":                 SessionModeWorktree,
		"existing":            SessionModeExistingWorktree,
		"existing_worktree":   SessionModeExistingWorktree,
		"existing-worktree":   SessionModeExistingWorktree,
		" Existing_Worktree ": SessionModeExistingWorktree,
		"main":                SessionModeMain,
		"main_dir":            SessionModeMain,
		"main-dir":            SessionModeMain,
		"main_repo":           SessionModeMain,
		"folder":              SessionModeMain,
		"quick":               SessionModeQuick,
		"quick_chat":          SessionModeQuick,
		"quick-chat":          SessionModeQuick,
		" QUICK ":             SessionModeQuick,
		"unknown-value":       SessionModeWorktree,
	}
	for input, want := range cases {
		if got := NormalizeSessionMode(input); got != want {
			t.Fatalf("NormalizeSessionMode(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestDefaultSessionModePreferencesRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cove", "preferences.json")
	for _, mode := range []string{SessionModeWorktree, SessionModeExistingWorktree, SessionModeMain, SessionModeQuick} {
		want := Preferences{DefaultSessionMode: mode}
		if err := Save(path, want); err != nil {
			t.Fatalf("save %s: %v", mode, err)
		}
		got, err := Load(path)
		if err != nil {
			t.Fatalf("load %s: %v", mode, err)
		}
		if got.DefaultSessionMode != mode {
			t.Fatalf("DefaultSessionMode mismatch: got %q want %q", got.DefaultSessionMode, mode)
		}
	}
}
