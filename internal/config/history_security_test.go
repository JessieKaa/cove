package config

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestSecureHistory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "config")
	path := filepath.Join(dir, "preferences.json")
	secret := "API_TOKEN=secretvalue"
	p := DefaultPreferences()
	p.Threads = []SavedThread{{ID: "thread", Messages: []SavedMessage{{Text: secret, Tools: []SavedToolItem{{Command: secret}}, ReasoningSteps: []string{secret}}}, Queue: []SavedPrompt{{Text: secret}}}}
	if err := Save(path, p); err != nil {
		t.Fatal(err)
	}
	if p.Threads[0].Messages[0].Text != secret {
		t.Fatal("modified live state")
	}
	for _, name := range []string{path, ThreadFilePath(path, "thread")} {
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), "secretvalue") {
			t.Fatal("secret persisted")
		}
		// Windows has no POSIX permission bits; Go reports 0666 there.
		if runtime.GOOS != "windows" {
			st, _ := os.Stat(name)
			if st.Mode().Perm() != 0600 {
				t.Fatal(st.Mode())
			}
		}
	}
	for _, name := range []string{dir, ThreadsDir(path)} {
		if runtime.GOOS == "windows" {
			continue
		}
		st, _ := os.Stat(name)
		if st.Mode().Perm() != 0700 {
			t.Fatal(st.Mode())
		}
	}
	if err := ClearHistory(path); err != nil {
		t.Fatal(err)
	}
	if HasThreadMessagesFile(path, "thread") {
		t.Fatal("history remains")
	}
	off := false
	p.PersistHistory = &off
	if err := Save(path, p); err != nil {
		t.Fatal(err)
	}
	if HasThreadMessagesFile(path, "thread") {
		t.Fatal("history written while disabled")
	}
}
func TestLimitAndCorruptPreserved(t *testing.T) {
	path := filepath.Join(t.TempDir(), "preferences.json")
	for _, b := range [][]byte{[]byte("{broken"), make([]byte, (8<<20)+1)} {
		if err := os.WriteFile(path, b, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(path); err == nil {
			t.Fatal("expected error")
		}
		st, err := os.Stat(path)
		if err != nil || st.Size() != int64(len(b)) {
			t.Fatal("original changed")
		}
	}
}
