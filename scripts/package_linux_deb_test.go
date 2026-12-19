package scripts_test

import (
	"crypto/sha256"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func debScriptPath(t *testing.T) string {
	t.Helper()
	p, err := filepath.Abs("package-linux-deb.sh")
	if err != nil {
		t.Fatalf("resolve script path: %v", err)
	}
	return p
}

func runDebScript(t *testing.T, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command("sh", append([]string{debScriptPath(t)}, args...)...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func TestPackageLinuxDebVersionMapping(t *testing.T) {
	if runtime.GOOS == "windows" {
		if _, err := exec.LookPath("sh"); err != nil {
			t.Skip("sh not available")
		}
	}
	valid := map[string]string{
		"v0.45.0":        "0.45.0",
		"v0.45.0-beta.1": "0.45.0~beta.1",
		"v0.45.0-rc.2":   "0.45.0~rc.2",
		"v0.43.3-fork":   "0.43.3~fork",
	}
	for tag, want := range valid {
		out, err := runDebScript(t, "version", tag)
		if err != nil {
			t.Fatalf("version %s: %v (%s)", tag, err, out)
		}
		if got := strings.TrimSpace(out); got != want {
			t.Fatalf("version %s = %q, want %q", tag, got, want)
		}
	}
	for _, tag := range []string{"v0.45.0-fork.1", "0.45.0", "v1.2", "v0.1.0;x", "ios-v0.1.0"} {
		if out, err := runDebScript(t, "version", tag); err == nil {
			t.Fatalf("version %s should fail, got %q", tag, out)
		}
	}
}

func writeFakeCove(t *testing.T, dir, version string) {
	t.Helper()
	path := filepath.Join(dir, "cove")
	body := "#!/bin/sh\necho 'cove " + version + "'\n"
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatalf("write fake binary: %v", err)
	}
}

func debFileHash(t *testing.T, path string) [32]byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read deb: %v", err)
	}
	return sha256.Sum256(data)
}

func TestPackageLinuxDebBuild(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("dpkg-deb is Linux-only")
	}
	if _, err := exec.LookPath("dpkg-deb"); err != nil {
		t.Skip("dpkg-deb not available")
	}
	const tag = "v0.45.0-fork"
	tmp := t.TempDir()
	stage := filepath.Join(tmp, "stage")
	if err := os.MkdirAll(stage, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFakeCove(t, stage, tag)

	t.Setenv("SOURCE_DATE_EPOCH", "1700000000")
	out := filepath.Join(tmp, "dist")
	if o, err := runDebScript(t, "build", tag, "amd64", stage, out); err != nil {
		t.Fatalf("build: %v (%s)", err, o)
	}
	deb := filepath.Join(out, "Cove-v0.45.0-fork-linux-amd64.deb")

	field := func(name string) string {
		t.Helper()
		cmd := exec.Command("dpkg-deb", "-f", deb, name)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("dpkg-deb -f %s: %v (%s)", name, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	for name, want := range map[string]string{
		"Package":      "cove",
		"Version":      "0.45.0~fork",
		"Architecture": "amd64",
		"Section":      "devel",
		"Maintainer":   "Cove Maintainers <noreply@github.com>",
	} {
		if got := field(name); got != want {
			t.Fatalf("control %s = %q, want %q", name, got, want)
		}
	}
	depends := field("Depends")
	for _, dep := range []string{"libgtk-4-1 (>= 4.14)", "libglib2.0-0", "libcairo2", "libgdk-pixbuf-2.0-0", "git"} {
		if !strings.Contains(depends, dep) {
			t.Fatalf("Depends %q missing %q", depends, dep)
		}
	}
	if got := field("Installed-Size"); got == "" || got == "0" {
		t.Fatalf("Installed-Size = %q", got)
	}

	contents, err := exec.Command("dpkg-deb", "--contents", deb).CombinedOutput()
	if err != nil {
		t.Fatalf("dpkg-deb --contents: %v (%s)", err, contents)
	}
	listing := string(contents)
	for _, want := range []string{
		"-rwxr-xr-x root/root",
		"./usr/bin/cove",
		"./usr/share/applications/cove.desktop",
		"./usr/share/icons/hicolor/512x512/apps/cove.png",
		"./usr/share/doc/cove/copyright",
	} {
		if !strings.Contains(listing, want) {
			t.Fatalf("contents missing %q:\n%s", want, listing)
		}
	}
	for _, line := range strings.Split(strings.TrimSpace(listing), "\n") {
		if !strings.Contains(line, " root/root ") {
			t.Fatalf("entry is not owned by root/root: %q", line)
		}
	}

	// Same inputs and same SOURCE_DATE_EPOCH must produce the same bytes.
	out2 := filepath.Join(tmp, "dist2")
	if o, err := runDebScript(t, "build", tag, "amd64", stage, out2); err != nil {
		t.Fatalf("rebuild: %v (%s)", err, o)
	}
	if a, b := debFileHash(t, deb), debFileHash(t, filepath.Join(out2, filepath.Base(deb))); a != b {
		t.Fatalf("build is not reproducible: %x vs %x", a, b)
	}

	// A missing binary fails without leaving a package behind.
	emptyStage := filepath.Join(tmp, "empty")
	if err := os.MkdirAll(emptyStage, 0o755); err != nil {
		t.Fatal(err)
	}
	failedOut := filepath.Join(tmp, "failed")
	if o, err := runDebScript(t, "build", tag, "amd64", emptyStage, failedOut); err == nil {
		t.Fatalf("build without binary should fail (%s)", o)
	}
	if _, err := os.Stat(failedOut); !os.IsNotExist(err) {
		t.Fatalf("failed build left output behind: %v", err)
	}

	// Unsupported architectures are rejected.
	if o, err := runDebScript(t, "build", tag, "arm64", stage, out); err == nil {
		t.Fatalf("arm64 build should be rejected (%s)", o)
	}
}
