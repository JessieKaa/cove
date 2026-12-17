package git

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func TestParseEditorCommand(t *testing.T) {
	tests := []struct {
		input string
		want  []string
		bad   bool
	}{
		{`editor 'a b' "c d" e\ f ""`, []string{"editor", "a b", "c d", "e f", ""}, false},
		{`editor "a\"b" 'c\d'`, []string{"editor", `a"b`, `c\d`}, false},
		{`editor 'oops`, nil, true}, {`editor "oops`, nil, true}, {`editor \`, nil, true}, {` `, nil, true}, {`""`, nil, true},
	}
	for _, tt := range tests {
		got, err := parseEditorCommand(tt.input)
		if (err != nil) != tt.bad || !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%q: %q, %v", tt.input, got, err)
		}
	}
}

func TestExpandEditorArgs(t *testing.T) {
	tests := []struct {
		args      []string
		line, col int
		want      []string
	}{
		{[]string{"{path}", "{target}", "{line}", "{col}", "{other}"}, 12, 3, []string{"a b", "a b:12:3", "12", "3", "{other}"}},
		{[]string{"{line}", "{col}", "", "x{line}", "{other}"}, 0, 0, []string{"", "x", "{other}", "a b"}},
		{[]string{"{target}"}, 0, 4, []string{"a b"}},
		{[]string{"{target}"}, 5, 0, []string{"a b:5"}},
	}
	for _, tt := range tests {
		if got := expandEditorArgs(tt.args, "a b", tt.line, tt.col); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("got %#v want %#v", got, tt.want)
		}
	}
	for _, placeholder := range []string{"{path}", "{target}", "{line}", "{col}"} {
		if _, err := editorCommand(EditorSpec{Command: "prog" + placeholder}); err == nil {
			t.Errorf("accepted %s in program", placeholder)
		}
	}
}

func TestPresetEditorArgs(t *testing.T) {
	for _, tt := range []struct {
		preset, cli, app string
		with             []string
	}{
		{"vscode", "code", "Visual Studio Code", []string{"--goto", "a b:3:4"}},
		{"cursor", "cursor", "Cursor", []string{"--goto", "a b:3:4"}},
		{"zed", "zed", "Zed", []string{"a b:3:4"}},
		{"unknown", "code", "Visual Studio Code", []string{"--goto", "a b:3:4"}},
	} {
		cli, app, args := presetEditorArgs(tt.preset, "a b", 3, 4)
		if cli != tt.cli || app != tt.app || !reflect.DeepEqual(args, tt.with) {
			t.Errorf("%s: %s %s %q", tt.preset, cli, app, args)
		}
		_, _, args = presetEditorArgs(tt.preset, "a b", 0, 4)
		if !reflect.DeepEqual(args, []string{"a b"}) {
			t.Fatal(args)
		}
	}
}

func TestValidateEditorSpec(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateEditorSpec(EditorSpec{Command: "'" + executable + "' {target}"}); err != nil {
		t.Fatal(err)
	}
	for _, cmd := range []string{"definitely-nonexistent-cove-editor-2025", `""`, `editor '`, "{path}"} {
		if err := ValidateEditorSpec(EditorSpec{Command: cmd}); err == nil {
			t.Errorf("accepted %q", cmd)
		}
	}
	for _, cmd := range []string{"", "   ", `""`, `'`} {
		if err := ValidateCustomEditorCommand(cmd); err == nil {
			t.Errorf("custom validation accepted %q", cmd)
		}
	}
	for _, preset := range []string{"", "vscode", "cursor", "zed", "unknown"} {
		if err := ValidateEditorSpec(EditorSpec{Preset: preset}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestResolveEditorProgram(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	bundle := filepath.Join(dir, "Editor.app")
	if err := os.Mkdir(bundle, 0755); err != nil {
		t.Fatal(err)
	}
	got, app, err := resolveEditorProgram(bundle, "darwin")
	if err != nil || !app || got != bundle {
		t.Fatalf("%q %v %v", got, app, err)
	}
	if _, _, err := resolveEditorProgram(bundle, "linux"); err == nil {
		t.Fatal("accepted bundle on linux")
	}
	if runtime.GOOS == "windows" {
		return
	}
	program := filepath.Join(dir, "editor")
	if err := os.WriteFile(program, []byte("test"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	for _, name := range []string{"editor", "~/editor"} {
		got, _, err := resolveEditorProgram(name, runtime.GOOS)
		if err != nil || !strings.HasSuffix(got, "editor") {
			t.Fatalf("%q: %q %v", name, got, err)
		}
	}
	if err := os.Chmod(program, 0644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := resolveEditorProgram(program, runtime.GOOS); err == nil {
		t.Fatal("accepted non-executable")
	}
}
