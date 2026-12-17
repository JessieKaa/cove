package core

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"cove/internal/agent"
	"cove/internal/config"
)

func quickDirTestEngine(path string, prefs config.Preferences) *Engine {
	e := &Engine{prefsPath: path, prefs: prefs, activeRuns: make(map[string]*activeRun), bus: NewEventBus(8), runner: &fakeRunner{}, closeCtx: context.Background()}
	e.hydrateFromPreferences(prefs)
	return e
}

func TestQuickDirCreatePersistHydrate(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(t.TempDir(), "prefs.json")
	prefs := config.DefaultPreferences()
	prefs.QuickChatDir = dir
	e := quickDirTestEngine(path, prefs)
	th, err := e.CreateThread(context.Background(), CreateThreadInput{WorkspaceMode: "quick"})
	if err != nil {
		t.Fatal(err)
	}
	if th.QuickDir != dir || th.WorktreePath != "" {
		t.Fatalf("quick thread paths: %+v", th)
	}
	loaded, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.QuickChatDir != dir || len(loaded.Threads) != 1 || loaded.Threads[0].QuickDir != dir {
		t.Fatalf("persisted preferences: %+v", loaded)
	}
	reloaded := quickDirTestEngine(path, loaded)
	got, err := reloaded.ThreadByID(th.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.QuickDir != dir || got.WorktreePath != "" {
		t.Fatalf("hydrated thread paths: %+v", got)
	}
}

func TestQuickDirCreateHomeFallback(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	e := quickDirTestEngine(filepath.Join(t.TempDir(), "prefs.json"), config.DefaultPreferences())
	th, err := e.CreateThread(context.Background(), CreateThreadInput{WorkspaceMode: "quick"})
	if err != nil {
		t.Fatal(err)
	}
	if th.QuickDir != home || th.WorktreePath != "" {
		t.Fatalf("quick thread paths: %+v", th)
	}
}

func TestQuickDirCreateInvalidDoesNotPersist(t *testing.T) {
	path := filepath.Join(t.TempDir(), "prefs.json")
	prefs := config.DefaultPreferences()
	prefs.QuickChatDir = filepath.Join(t.TempDir(), "missing")
	if err := config.Save(path, prefs); err != nil {
		t.Fatal(err)
	}
	e := quickDirTestEngine(path, prefs)
	if _, err := e.CreateThread(context.Background(), CreateThreadInput{WorkspaceMode: "quick"}); err == nil {
		t.Fatal("expected invalid directory error")
	}
	loaded, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(e.threads) != 0 || len(loaded.Threads) != 0 {
		t.Fatal("invalid thread was created or persisted")
	}
}

func TestQuickDirRunInvalidDoesNotStart(t *testing.T) {
	prefs := config.DefaultPreferences()
	prefs.QuickChatDir = filepath.Join(t.TempDir(), "missing")
	prefs.Threads = []config.SavedThread{{ID: "legacy", Workspace: "quick"}}
	e := quickDirTestEngine(filepath.Join(t.TempDir(), "prefs.json"), prefs)
	if _, err := e.SendMessage(context.Background(), "legacy", SendMessageInput{Text: "hello"}); err == nil {
		t.Fatal("expected invalid directory error")
	}
	th, err := e.ThreadByID("legacy") // Also verifies that the engine lock was released.
	if err != nil {
		t.Fatal(err)
	}
	if th.Status == "running" || len(th.Messages) != 0 || th.QuickDir != "" {
		t.Fatalf("failed turn mutated thread: %+v", th)
	}
}

func TestQuickDirLegacyThreadRunSnapshotsDefault(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(t.TempDir(), "prefs.json")
	prefs := config.DefaultPreferences()
	prefs.QuickChatDir = dir
	prefs.Threads = []config.SavedThread{{ID: "legacy", Workspace: "quick"}}
	e := quickDirTestEngine(path, prefs)
	if _, err := e.SendMessage(context.Background(), "legacy", SendMessageInput{Text: "hello"}); err != nil {
		t.Fatal(err)
	}
	e.bgWG.Wait()
	runner := e.runner.(*fakeRunner)
	runner.mu.Lock()
	got := runner.lastReq.WorktreePath
	runner.mu.Unlock()
	if got != dir {
		t.Fatalf("runner directory = %q, want %q", got, dir)
	}
	th, err := e.ThreadByID("legacy")
	if err != nil {
		t.Fatal(err)
	}
	if th.QuickDir != dir || th.WorktreePath != "" {
		t.Fatalf("thread paths: %+v", th)
	}
	loaded, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Threads) != 1 || loaded.Threads[0].QuickDir != dir {
		t.Fatalf("snapshot not persisted: %+v", loaded.Threads)
	}
}

func TestQuickDirInvalidPreservesQueuedFollowUp(t *testing.T) {
	dir := t.TempDir()
	type startedTurn struct{ finish func() }
	started := make(chan startedTurn, 2)
	runner := &fakeRunner{onStart: func(ctx context.Context, req agent.RunRequest, emit func(agent.Event)) (*agent.RunHandle, error) {
		done := make(chan struct{})
		finish := sync.OnceFunc(func() { close(done) })
		started <- startedTurn{finish: finish}
		return agent.NewRunHandle(finish, done), nil
	}}
	prefs := config.DefaultPreferences()
	prefs.QuickChatDir = dir
	prefsPath := filepath.Join(t.TempDir(), "prefs.json")
	if err := config.Save(prefsPath, prefs); err != nil {
		t.Fatal(err)
	}
	engine, err := NewEngine(Options{Runner: runner, PrefsPath: prefsPath})
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	thread, err := engine.CreateThread(t.Context(), CreateThreadInput{WorkspaceMode: "quick", Provider: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	_, _, events, unsub := engine.Bus().Subscribe(0)
	defer unsub()
	if _, err := engine.SendMessage(t.Context(), thread.ID, SendMessageInput{Text: "First"}); err != nil {
		t.Fatal(err)
	}
	var first startedTurn
	select {
	case first = <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for first turn")
	}
	if _, err := engine.SendMessage(t.Context(), thread.ID, SendMessageInput{Text: "Second"}); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	first.finish()
	finished := false
	gotError := false
	for !finished {
		select {
		case ev := <-events:
			if ev.Kind == "thread.error" {
				gotError = true
			}
			if ev.Kind == "thread.finished" {
				finished = true
			}
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for turn completion")
		}
	}
	snap, err := engine.ThreadByID(thread.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.QueuedMessages) != 1 || snap.QueuedMessages[0].Text != "Second" {
		t.Fatalf("queued follow-up dropped: %+v", snap.QueuedMessages)
	}
	if snap.Status != "ready" || !gotError {
		t.Fatalf("expected ready status and thread.error event, status=%q error=%v", snap.Status, gotError)
	}
	select {
	case <-started:
		t.Fatal("second turn started despite invalid quick directory")
	default:
	}
}
