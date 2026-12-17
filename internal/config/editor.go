package config

import "strings"

// External editor modes and presets.
const (
	EditorModePreset = "preset"
	EditorModeCustom = "custom"

	EditorPresetVSCode = "vscode"
	EditorPresetCursor = "cursor"
	EditorPresetZed    = "zed"
)

// EditorConfig stores the configured external editor. Preset mode selects one
// of Cove's built-in editor integrations; custom mode launches Command, a
// program-plus-arguments template with {path}/{line}/{col}/{target} placeholders.
type EditorConfig struct {
	Mode    string `json:"mode,omitempty"`    // "preset" | "custom"
	Preset  string `json:"preset,omitempty"`  // "vscode" | "cursor" | "zed"
	Command string `json:"command,omitempty"` // custom command template
}

// NormalizeEditorPreset maps presets and aliases to a supported preset name.
func NormalizeEditorPreset(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case EditorPresetCursor:
		return EditorPresetCursor
	case EditorPresetZed:
		return EditorPresetZed
	case "", EditorPresetVSCode, "vs-code", "code":
		return EditorPresetVSCode
	default:
		return EditorPresetVSCode
	}
}

// EditorPresetForIndex maps the legacy numeric ExternalEditor preference to a
// preset name.
func EditorPresetForIndex(idx int) string {
	switch idx {
	case 1:
		return EditorPresetCursor
	case 2:
		return EditorPresetZed
	default:
		return EditorPresetVSCode
	}
}

// EditorPresetIndex maps a preset name to the legacy numeric preference used
// by older Cove versions and legacy callers.
func EditorPresetIndex(preset string) int {
	switch NormalizeEditorPreset(preset) {
	case EditorPresetCursor:
		return 1
	case EditorPresetZed:
		return 2
	default:
		return 0
	}
}

// NormalizeEditorConfig fills defaults and trims persisted editor config.
func NormalizeEditorConfig(cfg EditorConfig) EditorConfig {
	mode := strings.ToLower(strings.TrimSpace(cfg.Mode))
	if mode != EditorModeCustom {
		mode = EditorModePreset
	}
	preset := NormalizeEditorPreset(cfg.Preset)
	if mode == EditorModeCustom {
		return EditorConfig{Mode: EditorModeCustom, Preset: preset, Command: strings.TrimSpace(cfg.Command)}
	}
	return EditorConfig{Mode: EditorModePreset, Preset: preset}
}

// ResolveExternalEditor returns the effective editor config, migrating the
// legacy int preference when no structured config is present.
func ResolveExternalEditor(p Preferences) EditorConfig {
	if p.ExternalEditorConfig != nil {
		return NormalizeEditorConfig(*p.ExternalEditorConfig)
	}
	return EditorConfig{Mode: EditorModePreset, Preset: EditorPresetForIndex(p.ExternalEditor)}
}
