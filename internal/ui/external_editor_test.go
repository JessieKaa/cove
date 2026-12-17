package coveui

import (
	"os"
	"path/filepath"
	"testing"

	"cove/internal/config"
	"cove/internal/git"
	"cove/internal/i18n"
)

func TestExternalEditorPreferences(t *testing.T) {
	a, _ := newHeadlessApp(false, "en")
	defer a.Close()
	for i := 0; i < 3; i++ {
		a.ApplyPreferences("", config.Preferences{ExternalEditor: i})
		if a.ExternalEditor.Mode != config.EditorModePreset || a.ExternalEditor.Preset != config.EditorPresetForIndex(i) || a.sig.externalEditor.Peek() != i {
			t.Fatalf("legacy %d: %+v", i, a.ExternalEditor)
		}
	}
	cfg := config.EditorConfig{Mode: config.EditorModeCustom, Preset: config.EditorPresetCursor, Command: "editor --goto {target}"}
	a.ApplyPreferences(filepath.Join(t.TempDir(), "prefs.json"), config.Preferences{ExternalEditorConfig: &cfg})
	if a.ExternalEditor != cfg || a.sig.externalEditor.Peek() != 3 || a.sig.externalEditorCommand.Peek() != cfg.Command {
		t.Fatalf("custom: %+v", a.ExternalEditor)
	}
	done := make(chan error, 1)
	a.savePreferencesAfter(func(err error) { done <- err })
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	p, err := config.Load(a.PrefsPath)
	if err != nil {
		t.Fatal(err)
	}
	if p.ExternalEditor != 1 || p.ExternalEditorConfig == nil || *p.ExternalEditorConfig != cfg {
		t.Fatalf("saved: %+v", p.ExternalEditorConfig)
	}
	a.ApplyPreferences(a.PrefsPath, p)
	if a.ExternalEditor != cfg {
		t.Fatal(a.ExternalEditor)
	}
}

func TestEditorSpecAndProgram(t *testing.T) {
	a, _ := newHeadlessApp(false, "en")
	defer a.Close()
	for _, p := range []string{config.EditorPresetVSCode, config.EditorPresetCursor, config.EditorPresetZed} {
		a.ExternalEditor = config.EditorConfig{Mode: config.EditorModePreset, Preset: p}
		if got := a.editorSpec(); got != (git.EditorSpec{Preset: p}) {
			t.Fatal(got)
		}
	}
	a.ExternalEditor = config.EditorConfig{Mode: config.EditorModeCustom, Preset: config.EditorPresetCursor, Command: "my editor"}
	if got := a.editorSpec(); got != (git.EditorSpec{Command: "my editor"}) {
		t.Fatal(got)
	}
	for _, tc := range []struct{ path, cmd, want string }{{"/some app/editor", "", `"/some app/editor" {path}`}, {"/new app", `"old app" --goto {target}`, `"/new app" --goto {target}`}, {"/bin/editor", "old -w {path}", "/bin/editor -w {path}"}} {
		if got := editorCommandWithProgram(tc.path, tc.cmd); got != tc.want {
			t.Errorf("got %q want %q", got, tc.want)
		}
	}
}

func TestExternalEditorSettings(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, locale := range []string{"en", "zh-Hans"} {
		for _, dark := range []bool{false, true} {
			t.Run(locale+map[bool]string{true: "-dark", false: "-light"}[dark], func(t *testing.T) {
				a, tester := newHeadlessApp(dark, locale)
				defer a.Close()
				a.ShowSettings = true
				a.SettingsSection = settingsSecGeneral
				a.Sync()
				tester.Frame()
				if !tester.HasText(i18n.T(locale, "settings.general.editor")) {
					t.Fatal("missing editor")
				}
				if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
					savePNG(t, filepath.Join(dir, "editor-preset-"+locale+map[bool]string{true: "-dark", false: "-light"}[dark]+".png"), tester.Image())
				}
				a.sig.settingsSearch.Set("command")
				tester.Frame()
				if !tester.HasText(i18n.T(locale, "settings.general.editor")) {
					t.Fatal("search did not find editor")
				}
				if err := tester.Click(i18n.T(locale, "settings.general.editorCustom")); err != nil {
					t.Fatal(err)
				}
				tester.Frame()
				if !tester.HasText(i18n.T(locale, "settings.general.editorCommand")) {
					t.Fatal("missing command")
				}
				a.sig.settingsSearch.Set("")
				tester.Frame()
				if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
					savePNG(t, filepath.Join(dir, "editor-custom-"+locale+map[bool]string{true: "-dark", false: "-light"}[dark]+".png"), tester.Image())
				}
				a.sig.externalEditorCommand.Set(editorCommandWithProgram(exe, ""))
				a.submitEditorCommand()
				saved := a.ExternalEditor.Command
				if saved == "" {
					t.Fatal("valid rejected")
				}
				a.uiCtx = nil
				a.sig.externalEditorCommand.Set(`"unterminated`)
				a.submitEditorCommand()
				if a.ExternalEditor.Command != saved || a.sig.externalEditorCommand.Peek() != saved || a.pendingToast == "" {
					t.Fatal("invalid accepted")
				}
			})
		}
	}
}

func TestEditorFileHook(t *testing.T) {
	a, _ := newHeadlessApp(false, "en")
	defer a.Close()
	var p string
	var line, col int
	a.openEditorFileFunc = func(path string, l, c int) { p, line, col = path, l, c }
	a.openLocalFileInEditor("/tmp/example", 12, 3)
	if p != "/tmp/example" || line != 12 || col != 3 {
		t.Fatal(p, line, col)
	}
}
