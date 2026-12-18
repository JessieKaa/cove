package coveui

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/plugins/terminal"
)

func TestTerminalSecurityOptions(t *testing.T) {
	a := NewApp()
	defer a.Close()
	for _, kind := range []string{"terminal-tray", "agent-tui"} {
		o := a.terminalOptionsFor("/tmp", nil, nil, kind)
		if !o.NoClipboardWrite || o.ClipboardRead != terminal.ClipboardDeny || o.OpenLink == nil {
			t.Fatalf("unsafe terminal options for %s", kind)
		}
		if !o.OpenLink("javascript:alert(1)") {
			t.Fatal("terminal fallback could open unsafe link")
		}
	}
}
func TestUntrustedLinkConfirmation(t *testing.T) {
	a, tester := newHeadlessApp(false, "en")
	defer a.Close()
	var opened string
	a.openURLFunc = func(s string) { opened = s }
	a.openUntrustedWebLink("javascript:alert(1)")
	if opened != "" || a.linkConfirmOpen.Get() {
		t.Fatal("invalid URL reached opener")
	}
	a.openUntrustedWebLink("https://example.org/path")
	tester.Frame()
	if opened != "https://example.org/path" || a.linkConfirmOpen.Get() {
		t.Fatalf("validated web link should open directly, got %q", opened)
	}
	// Local paths opened through the OS still require confirmation in UI mode.
	// Clear the test opener so production confirmation path is exercised.
	a.openURLFunc = nil
	localFile := filepath.Join(t.TempDir(), "sample.bin")
	if err := os.WriteFile(localFile, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	a.openLocalPath(localFile)
	tester.Frame()
	if !a.linkConfirmOpen.Get() {
		t.Fatal("local path bypassed confirmation")
	}
}

func TestCheckedMarkdownPath(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	f := filepath.Join(outside, "target")
	if err := os.WriteFile(f, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "escape")
	if err := os.Symlink(f, link); err != nil {
		t.Skip(err)
	}
	if _, _, ok := checkedMarkdownPath(root, link); ok {
		t.Fatal("symlink escape accepted")
	}
	if _, inside, ok := checkedMarkdownPath(root, f); !ok || inside {
		t.Fatal("explicit outside path not classified")
	}
}
