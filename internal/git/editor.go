package git

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"unicode"

	"cove/internal/process"
)

// EditorSpec selects a preset or a custom command template. Command takes precedence.
type EditorSpec struct {
	Preset  string
	Command string
}

func normalizeEditorPreset(p string) string {
	switch strings.ToLower(strings.TrimSpace(p)) {
	case "cursor":
		return "cursor"
	case "zed":
		return "zed"
	default:
		return "vscode"
	}
}

// isEditorEscapeRune reports whether a backslash escapes the given rune.
// Only quotes, whitespace, and another backslash are escapable so Windows
// paths such as C:\Users\me\app.exe survive parsing unchanged.
func isEditorEscapeRune(r rune) bool {
	return r == '\\' || r == '\'' || r == '"' || unicode.IsSpace(r)
}

// parseEditorCommand splits a command into argv without invoking a shell.
func parseEditorCommand(s string) ([]string, error) {
	var args []string
	var b strings.Builder
	var quote rune
	started, escaped := false, false
	runes := []rune(s)
	for i, r := range runes {
		if escaped {
			b.WriteRune(r)
			started = true
			escaped = false
			continue
		}
		if r == '\\' && quote != '\'' {
			if i+1 < len(runes) && isEditorEscapeRune(runes[i+1]) {
				escaped = true
				started = true
				continue
			}
			if i+1 == len(runes) {
				return nil, fmt.Errorf("editor command ends with an escape")
			}
			b.WriteRune(r)
			started = true
			continue
		}
		if quote != 0 {
			if r == quote {
				quote = 0
			} else {
				b.WriteRune(r)
			}
			continue
		}
		if r == '\'' || r == '"' {
			quote = r
			started = true
			continue
		}
		if unicode.IsSpace(r) {
			if started {
				args = append(args, b.String())
				b.Reset()
				started = false
			}
			continue
		}
		b.WriteRune(r)
		started = true
	}
	if escaped {
		return nil, fmt.Errorf("editor command ends with an escape")
	}
	if quote != 0 {
		return nil, fmt.Errorf("unmatched quote in editor command")
	}
	if started {
		args = append(args, b.String())
	}
	if len(args) == 0 || args[0] == "" {
		return nil, fmt.Errorf("empty editor command")
	}
	return args, nil
}

func editorCommand(spec EditorSpec) ([]string, error) {
	args, err := parseEditorCommand(spec.Command)
	if err != nil {
		return nil, err
	}
	for _, p := range []string{"{path}", "{target}", "{line}", "{col}"} {
		if strings.Contains(args[0], p) {
			return nil, fmt.Errorf("editor placeholder %s in program", p)
		}
	}
	return args, nil
}

// resolveEditorProgram resolves a custom program and reports macOS app bundles.
func resolveEditorProgram(program, goos string) (string, bool, error) {
	program = expandHome(program)
	if filepath.IsAbs(program) || strings.ContainsAny(program, `/\`) {
		candidates := []string{program}
		if goos == "windows" && filepath.Ext(program) == "" {
			for _, ext := range []string{".exe", ".cmd", ".bat"} {
				candidates = append(candidates, program+ext)
			}
		}
		for _, candidate := range candidates {
			info, err := os.Stat(candidate)
			if err != nil {
				continue
			}
			if info.IsDir() {
				if goos == "darwin" && strings.EqualFold(filepath.Ext(candidate), ".app") {
					abs, err := filepath.Abs(candidate)
					if err != nil {
						return "", false, err
					}
					return abs, true, nil
				}
				continue
			}
			if !info.Mode().IsRegular() || (goos != "windows" && info.Mode().Perm()&0111 == 0) {
				continue
			}
			abs, err := filepath.Abs(candidate)
			if err != nil {
				return "", false, err
			}
			return abs, false, nil
		}
	} else {
		names := []string{program}
		if goos == "windows" {
			names = append(names, program+".cmd", program+".exe")
		}
		for _, name := range names {
			if bin, err := exec.LookPath(name); err == nil {
				return bin, false, nil
			}
		}
	}
	return "", false, fmt.Errorf("editor program not found or not executable: %q", program)
}

// ValidateCustomEditorCommand validates a non-empty custom editor command template.
func ValidateCustomEditorCommand(command string) error {
	if strings.TrimSpace(command) == "" {
		return fmt.Errorf("editor command is required")
	}
	args, err := editorCommand(EditorSpec{Command: command})
	if err != nil {
		return err
	}
	_, _, err = resolveEditorProgram(args[0], runtime.GOOS)
	return err
}

// ValidateEditorSpec validates a custom command when present; preset specs do
// not require an installed editor.
func ValidateEditorSpec(spec EditorSpec) error {
	if strings.TrimSpace(spec.Command) == "" {
		return nil
	}
	return ValidateCustomEditorCommand(spec.Command)
}

func editorTarget(path string, line, col int) string {
	if line > 0 {
		path += ":" + strconv.Itoa(line)
		if col > 0 {
			path += ":" + strconv.Itoa(col)
		}
	}
	return path
}

func expandEditorArgs(args []string, path string, line, col int) []string {
	lineStr, colStr := "", ""
	if line > 0 {
		lineStr = strconv.Itoa(line)
	}
	if col > 0 {
		colStr = strconv.Itoa(col)
	}
	replacer := strings.NewReplacer("{path}", path, "{target}", editorTarget(path, line, col), "{line}", lineStr, "{col}", colStr)
	out := make([]string, 0, len(args)+1)
	hasPath := false
	for _, arg := range args {
		if strings.Contains(arg, "{path}") || strings.Contains(arg, "{target}") {
			hasPath = true
		}
		expanded := replacer.Replace(arg)
		if expanded == "" && (strings.Contains(arg, "{line}") || strings.Contains(arg, "{col}")) {
			continue
		}
		out = append(out, expanded)
	}
	if !hasPath {
		out = append(out, path)
	}
	return out
}

func presetEditorArgs(preset, path string, line, col int) (cli, app string, args []string) {
	switch normalizeEditorPreset(preset) {
	case "cursor":
		cli, app = "cursor", "Cursor"
	case "zed":
		cli, app = "zed", "Zed"
	default:
		cli, app = "code", "Visual Studio Code"
	}
	target := editorTarget(path, line, col)
	if line > 0 && cli != "zed" {
		return cli, app, []string{"--goto", target}
	}
	return cli, app, []string{target}
}

// OpenPathWithEditor opens a path using the selected editor.
func OpenPathWithEditor(spec EditorSpec, path string) error {
	return OpenFileWithEditor(spec, path, 0, 0)
}

// OpenFileWithEditor opens a path, optionally at a line and column.
func OpenFileWithEditor(spec EditorSpec, path string, line, col int) error {
	path = expandHome(path)
	if strings.TrimSpace(spec.Command) != "" {
		argv, err := editorCommand(spec)
		if err != nil {
			return err
		}
		bin, bundle, err := resolveEditorProgram(argv[0], runtime.GOOS)
		if err != nil {
			return err
		}
		args := expandEditorArgs(argv[1:], path, line, col)
		if bundle {
			args = append([]string{"-a", bin, "--args"}, args...)
			bin = "open"
		}
		cmd := exec.Command(bin, args...)
		process.HideConsoleWindow(cmd)
		return startDetached(cmd)
	}
	cli, app, args := presetEditorArgs(spec.Preset, path, line, col)
	bin, err := exec.LookPath(cli)
	if err != nil && runtime.GOOS == "windows" {
		for _, ext := range []string{".cmd", ".exe"} {
			if bin, err = exec.LookPath(cli + ext); err == nil {
				break
			}
		}
	}
	if err == nil {
		cmd := exec.Command(bin, args...)
		process.HideConsoleWindow(cmd)
		return startDetached(cmd)
	}
	if runtime.GOOS == "darwin" {
		return startDetached(exec.Command("open", "-a", app, path))
	}
	return fmt.Errorf("editor CLI %q not found in PATH", cli)
}
