package core

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"cove/internal/config"
)

func TestDefaultSessionModeWorktree(t *testing.T) {
	for _, mode := range []string{"", config.SessionModeWorktree, config.SessionModeExistingWorktree, "invalid"} {
		t.Run("mode="+mode, func(t *testing.T) {
			repoDir := t.TempDir()
			initTempGitRepo(t, repoDir)
			prefs := config.DefaultPreferences()
			prefs.DefaultSessionMode = mode
			prefs.WorktreeRoot = t.TempDir()
			e := quickDirTestEngine(filepath.Join(t.TempDir(), "prefs.json"), prefs)
			th, err := e.CreateThread(context.Background(), CreateThreadInput{RepoPath: repoDir})
			if err != nil {
				t.Fatal(err)
			}
			if th.Workspace != "worktree" || th.WorktreePath == "" || th.WorktreePath == repoDir {
				t.Fatalf("expected a new worktree: %+v", th)
			}
		})
	}
}

func TestDefaultSessionModeQuickPersistHydrate(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(t.TempDir(), "prefs.json")
	prefs := config.DefaultPreferences()
	prefs.DefaultSessionMode = config.SessionModeQuick
	prefs.QuickChatDir = dir
	e := quickDirTestEngine(path, prefs)
	th, err := e.CreateThread(context.Background(), CreateThreadInput{})
	if err != nil {
		t.Fatal(err)
	}
	if th.Workspace != "quick" || th.QuickDir != dir {
		t.Fatalf("unexpected thread: %+v", th)
	}
	loaded, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.DefaultSessionMode != config.SessionModeQuick {
		t.Fatalf("persisted default = %q", loaded.DefaultSessionMode)
	}
	reloaded := quickDirTestEngine(path, loaded)
	got, err := reloaded.ThreadByID(th.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Workspace != "quick" || got.QuickDir != dir {
		t.Fatalf("hydrated thread: %+v", got)
	}
	next, err := reloaded.CreateThread(context.Background(), CreateThreadInput{})
	if err != nil || next.Workspace != "quick" || next.QuickDir != dir {
		t.Fatalf("reloaded default: %+v, %v", next, err)
	}
}

func TestDefaultSessionModeMainAndOverrides(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	prefs := config.DefaultPreferences()
	prefs.DefaultSessionMode = config.SessionModeMain
	prefs.QuickChatDir = ""
	e := quickDirTestEngine(filepath.Join(t.TempDir(), "prefs.json"), prefs)
	dir := t.TempDir()
	repo, err := e.RegisterRepo(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, input := range []CreateThreadInput{{RepoPath: dir}, {RepoName: repo.ID}} {
		th, err := e.CreateThread(context.Background(), input)
		if err != nil {
			t.Fatal(err)
		}
		if th.Workspace != "main" || th.WorktreePath != dir {
			t.Fatalf("unexpected main thread: %+v", th)
		}
	}
	th, err := e.CreateThread(context.Background(), CreateThreadInput{})
	if err != nil || th.Workspace != "quick" || th.QuickDir != home {
		t.Fatalf("main fallback: %+v, %v", th, err)
	}
	if _, err := e.CreateThread(context.Background(), CreateThreadInput{RepoName: "unknown"}); !errors.Is(err, ErrRepoNotFound) {
		t.Fatalf("unknown repo: %v", err)
	}
	th, err = e.CreateThread(context.Background(), CreateThreadInput{WorkspaceMode: "main"})
	if err != nil || th.Workspace != "main" || th.WorktreePath != "" {
		t.Fatalf("explicit main: %+v, %v", th, err)
	}
	th, err = e.CreateThread(context.Background(), CreateThreadInput{WorkspaceMode: "quick", RepoPath: dir})
	if err != nil || th.Workspace != "quick" || th.QuickDir != home {
		t.Fatalf("explicit quick: %+v, %v", th, err)
	}

	prefs.DefaultSessionMode = config.SessionModeQuick
	e = quickDirTestEngine(filepath.Join(t.TempDir(), "prefs.json"), prefs)
	th, err = e.CreateThread(context.Background(), CreateThreadInput{WorkspaceMode: "main", RepoPath: dir})
	if err != nil || th.Workspace != "main" || th.WorktreePath != dir {
		t.Fatalf("explicit main overrides quick: %+v, %v", th, err)
	}
}
