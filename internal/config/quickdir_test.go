package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestExpandHomePath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	if got := ExpandHomePath("  ~/notes  "); got != filepath.Join(home, "notes") {
		t.Fatalf("expected expanded home path, got %q", got)
	}
	if got := ExpandHomePath("~"); got != home {
		t.Fatalf("expected bare tilde to resolve home, got %q", got)
	}
	if got := ExpandHomePath("/tmp/plain"); got != "/tmp/plain" {
		t.Fatalf("expected absolute path unchanged, got %q", got)
	}
	if got := ExpandHomePath(""); got != "" {
		t.Fatalf("expected empty path unchanged, got %q", got)
	}
}

func TestResolveQuickChatDirPrecedenceAndValidation(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	explicitDir := filepath.Join(t.TempDir(), "explicit")
	configuredDir := filepath.Join(t.TempDir(), "configured")
	if err := os.MkdirAll(explicitDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(configuredDir, 0o755); err != nil {
		t.Fatal(err)
	}
	filePath := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(filePath, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	got, err := ResolveQuickChatDir(explicitDir, configuredDir)
	if err != nil {
		t.Fatalf("explicit dir: %v", err)
	}
	if got != filepath.Clean(explicitDir) {
		t.Fatalf("explicit precedence mismatch: got %q want %q", got, filepath.Clean(explicitDir))
	}

	got, err = ResolveQuickChatDir("", configuredDir)
	if err != nil {
		t.Fatalf("configured dir: %v", err)
	}
	if got != filepath.Clean(configuredDir) {
		t.Fatalf("configured fallback mismatch: got %q want %q", got, filepath.Clean(configuredDir))
	}

	got, err = ResolveQuickChatDir("", "")
	if err != nil {
		t.Fatalf("home fallback: %v", err)
	}
	if got != filepath.Clean(home) {
		t.Fatalf("home fallback mismatch: got %q want %q", got, filepath.Clean(home))
	}

	tildeDir := filepath.Join(home, "tilde-target")
	if err := os.MkdirAll(tildeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	got, err = ResolveQuickChatDir("", "~/tilde-target")
	if err != nil {
		t.Fatalf("tilde configured dir: %v", err)
	}
	if got != filepath.Clean(tildeDir) {
		t.Fatalf("tilde expansion mismatch: got %q want %q", got, filepath.Clean(tildeDir))
	}

	if _, err := ResolveQuickChatDir(filepath.Join(t.TempDir(), "missing"), ""); err == nil {
		t.Fatal("expected error for missing explicit directory")
	}
	if _, err := ResolveQuickChatDir("", filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("expected error for missing configured directory")
	}
	if _, err := ResolveQuickChatDir("", filePath); err == nil {
		t.Fatal("expected error for non-directory path")
	}
	if _, err := ResolveQuickChatDir("relative/dir", ""); err == nil {
		t.Fatal("expected error for relative path")
	}
}

func TestQuickChatDirPreferencesRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cove", "preferences.json")
	want := Preferences{
		QuickChatDir: "~/notes",
		Threads: []SavedThread{{
			ID:        "th-quick",
			Title:     "Quick",
			Workspace: "quick",
			QuickDir:  "/tmp/quick-work",
			Provider:  "claude",
		}},
	}
	if err := Save(path, want); err != nil {
		t.Fatalf("save prefs: %v", err)
	}
	got, err := Load(path)
	if err != nil {
		t.Fatalf("load prefs: %v", err)
	}
	if got.QuickChatDir != want.QuickChatDir {
		t.Fatalf("QuickChatDir mismatch: got %q want %q", got.QuickChatDir, want.QuickChatDir)
	}
	if len(got.Threads) != 1 || got.Threads[0].QuickDir != want.Threads[0].QuickDir {
		t.Fatalf("QuickDir mismatch: got %+v", got.Threads)
	}
}
