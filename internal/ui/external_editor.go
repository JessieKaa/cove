package coveui

import (
	"strings"
	"unicode"

	"cove/internal/config"
	"cove/internal/git"
	"github.com/egoist/mygo"
)

func (a *App) editorOption() int {
	cfg := config.NormalizeEditorConfig(a.ExternalEditor)
	if cfg.Mode == config.EditorModeCustom {
		return 3
	}
	return config.EditorPresetIndex(cfg.Preset)
}

func (a *App) editorSpec() git.EditorSpec {
	cfg := config.NormalizeEditorConfig(a.ExternalEditor)
	if cfg.Mode == config.EditorModeCustom {
		return git.EditorSpec{Command: cfg.Command}
	}
	return git.EditorSpec{Preset: cfg.Preset}
}

func (a *App) selectEditor(v int) {
	if v < 0 || v > 3 || v == a.editorOption() {
		return
	}
	if v == 3 {
		cfg := config.NormalizeEditorConfig(a.ExternalEditor)
		a.ExternalEditor = config.EditorConfig{Mode: config.EditorModeCustom, Preset: cfg.Preset, Command: a.sig.externalEditorCommand.Peek()}
	} else {
		a.ExternalEditor = config.EditorConfig{Mode: config.EditorModePreset, Preset: config.EditorPresetForIndex(v)}
		a.sig.externalEditorCommand.Set("")
	}
	a.savePreferences()
	a.markSettings()
}

func (a *App) submitEditorCommand() {
	input := strings.TrimSpace(a.sig.externalEditorCommand.Peek())
	if err := git.ValidateCustomEditorCommand(input); err != nil {
		a.toast(a.tf("toast.editorCommandInvalid", map[string]any{"err": err.Error()}))
		a.sig.externalEditorCommand.Set(a.ExternalEditor.Command)
		return
	}
	cfg := config.NormalizeEditorConfig(a.ExternalEditor)
	cfg.Mode = config.EditorModeCustom
	cfg.Command = input
	a.ExternalEditor = cfg
	a.sig.externalEditorCommand.Set(input)
	a.savePreferences()
	a.markSettings()
}

// editorCommandWithProgram replaces the first command token without changing its arguments.
func editorCommandWithProgram(path, command string) string {
	program := path
	if strings.ContainsAny(path, " \t\r\n\"'") {
		program = "\"" + strings.ReplaceAll(strings.ReplaceAll(path, "\\", "\\\\"), "\"", "\\\"") + "\""
	}
	command = strings.TrimLeftFunc(command, unicode.IsSpace)
	if command == "" {
		return program + " {path}"
	}
	var quote rune
	escaped := false
	for i, r := range command {
		if escaped {
			escaped = false
			continue
		}
		if r == '\\' && quote != '\'' {
			escaped = true
			continue
		}
		if quote != 0 {
			if r == quote {
				quote = 0
			}
			continue
		}
		if r == '\'' || r == '"' {
			quote = r
			continue
		}
		if unicode.IsSpace(r) {
			return program + command[i:]
		}
	}
	return program
}

func (a *App) pickEditorProgram() {
	if a.Win == nil {
		return
	}
	title := a.t("settings.general.editorBrowse")
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: a.Win, Title: title, Directory: false})
		if err != nil || len(paths) == 0 {
			return
		}
		a.runOnUI(func() {
			a.sig.externalEditorCommand.Set(editorCommandWithProgram(paths[0], a.sig.externalEditorCommand.Peek()))
			a.submitEditorCommand()
		})
	}()
}
