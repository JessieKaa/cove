package workspace

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestInspectAndRunSetup(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows execution is fail closed")
	}
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, ".cove"), 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, ".cove", "setup.sh")
	if err := os.WriteFile(path, []byte("printf 'ok' > marker\nprintf done\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "setup.sh"), []byte("exit 1"), 0600); err != nil {
		t.Fatal(err)
	}
	script, err := InspectSetupScript(dir, dir)
	if err != nil {
		t.Fatal(err)
	}
	if script.RelPath != ".cove/setup.sh" || !strings.Contains(script.Preview, "marker") {
		t.Fatalf("bad inspection: %+v", script)
	}
	if _, err := os.Stat(filepath.Join(dir, "marker")); !os.IsNotExist(err) {
		t.Fatal("inspection executed script")
	}
	out, err := RunSetupScript(context.Background(), *script)
	if err != nil || out != "done" {
		t.Fatalf("run %q: %v", out, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "marker")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("exit 0"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := RunSetupScript(context.Background(), *script); err == nil {
		t.Fatal("changed script accepted")
	}
}

func TestSetupRejectsEscape(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "setup.sh")
	if err := os.WriteFile(outside, []byte("exit 0"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "setup.sh")); err != nil {
		t.Skip(err)
	}
	if _, err := InspectSetupScript(dir, dir); err == nil {
		t.Fatal("accepted symlink escape")
	}
	if _, err := RunSetupScript(context.Background(), SetupScript{WorktreePath: dir, RelPath: "setup.sh", AbsPath: outside}); err == nil {
		t.Fatal("accepted forged script")
	}
}
