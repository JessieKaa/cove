package config

import (
	"path/filepath"
	"testing"
)

func TestResolveExternalEditorLegacyMigration(t *testing.T) {
	cases := map[int]string{
		0: EditorPresetVSCode,
		1: EditorPresetCursor,
		2: EditorPresetZed,
		9: EditorPresetVSCode,
	}
	for idx, want := range cases {
		got := ResolveExternalEditor(Preferences{ExternalEditor: idx})
		if got.Mode != EditorModePreset || got.Preset != want {
			t.Fatalf("legacy idx %d: got %+v want preset %s", idx, got, want)
		}
	}
}

func TestResolveExternalEditorStructuredConfig(t *testing.T) {
	custom := EditorConfig{Mode: EditorModeCustom, Preset: EditorPresetZed, Command: "  subl {target}  "}
	got := ResolveExternalEditor(Preferences{
		ExternalEditor:       0,
		ExternalEditorConfig: &custom,
	})
	if got.Mode != EditorModeCustom || got.Preset != EditorPresetZed || got.Command != "subl {target}" {
		t.Fatalf("custom config mismatch: %+v", got)
	}
	emptyCustom := EditorConfig{Mode: EditorModeCustom}
	got = ResolveExternalEditor(Preferences{ExternalEditorConfig: &emptyCustom})
	if got.Mode != EditorModeCustom || got.Command != "" || got.Preset != EditorPresetVSCode {
		t.Fatalf("empty custom should remain custom for explicit validation: %+v", got)
	}
	preset := EditorConfig{Mode: "unknown", Preset: "cursor", Command: "ignored"}
	got = ResolveExternalEditor(Preferences{ExternalEditorConfig: &preset})
	if got.Mode != EditorModePreset || got.Preset != EditorPresetCursor || got.Command != "" {
		t.Fatalf("preset normalization mismatch: %+v", got)
	}
}

func TestEditorPresetIndexRoundTrip(t *testing.T) {
	for idx, want := range map[int]string{0: EditorPresetVSCode, 1: EditorPresetCursor, 2: EditorPresetZed} {
		preset := EditorPresetForIndex(idx)
		if preset != want {
			t.Fatalf("preset %d = %q, want %q", idx, preset, want)
		}
		if got := EditorPresetIndex(preset); got != idx {
			t.Fatalf("index %q = %d, want %d", preset, got, idx)
		}
	}
}

func TestExternalEditorConfigRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cove", "preferences.json")
	cfg := EditorConfig{Mode: EditorModeCustom, Preset: EditorPresetCursor, Command: "subl {path}:{line}"}
	want := Preferences{ExternalEditor: 1, ExternalEditorConfig: &cfg}
	if err := Save(path, want); err != nil {
		t.Fatalf("save: %v", err)
	}
	loaded, err := Load(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if loaded.ExternalEditor != 1 || loaded.ExternalEditorConfig == nil || *loaded.ExternalEditorConfig != cfg {
		t.Fatalf("roundtrip mismatch: %+v %+v", loaded.ExternalEditor, loaded.ExternalEditorConfig)
	}
	resolved := ResolveExternalEditor(loaded)
	if resolved != cfg {
		t.Fatalf("resolved mismatch: %+v", resolved)
	}
}
