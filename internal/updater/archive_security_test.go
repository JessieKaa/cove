package updater

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"
)

func TestArchiveSecurityPathsAndLimits(t *testing.T) {
	for _, name := range []string{"../x", "a/../x", "/tmp/x", `C:\x`, `\\host\x`, "x\x00y"} {
		if _, err := safeJoin(t.TempDir(), name); err == nil {
			t.Errorf("accepted %q", name)
		}
	}
	var b extractBudget
	if b.add(maxExtractSingle+1) == nil {
		t.Fatal("accepted oversized entry")
	}
	b = extractBudget{count: maxExtractFiles}
	if b.add(0) == nil {
		t.Fatal("accepted too many entries")
	}
	b = extractBudget{bytes: maxExtractTotal}
	if b.add(1) == nil {
		t.Fatal("accepted excessive total")
	}
}
func TestDittoPreflightRejectsEscapingLink(t *testing.T) {
	f, err := os.Create(filepath.Join(t.TempDir(), "test.zip"))
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(f)
	h := &zip.FileHeader{Name: "Cove.app/link", Method: zip.Store}
	h.SetMode(os.ModeSymlink | 0777)
	w, err := z.CreateHeader(h)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("../../outside")); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := preflightZip(f.Name()); err == nil {
		t.Fatal("accepted escaping link")
	}
}
func TestStageRejectsOutsideAndSymlink(t *testing.T) {
	root := t.TempDir()
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "cove")
	if err := os.WriteFile(out, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := validateStaged(&StagedUpdate{StageDir: root, NewPath: out}); err == nil {
		t.Fatal("accepted outside path")
	}
	link := filepath.Join(root, "cove")
	if err := os.Symlink(out, link); err != nil {
		t.Skip(err)
	}
	if err := validateStaged(&StagedUpdate{StageDir: root, NewPath: link}); err == nil {
		t.Fatal("accepted escaping link")
	}
}
