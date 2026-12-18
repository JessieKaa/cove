package security

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWebURLPolicy(t *testing.T) {
	p := URLPolicy{AllowHTTP: true, AllowMail: true}
	for _, s := range []string{"https://example.org/path?q=a&b=c", "http://example.org/", "mailto:a@example.org"} {
		if _, err := p.ValidateWebURL(s); err != nil {
			t.Errorf("reject %q: %v", s, err)
		}
	}
	for _, s := range []string{"file:///tmp/a", "javascript:alert(1)", "https://user:pass@example.org", "https://example.org/%0a", "https://example.org/\x00", " https://example.org", "mailto:a@example.org?subject=x%0d%0aBcc:y", "https://example.org/" + strings.Repeat("x", 4096), "https:///missing"} {
		if _, err := p.ValidateWebURL(s); err == nil {
			t.Errorf("accepted %q", s)
		}
	}
	if _, err := (URLPolicy{}).ValidateWebURL("http://example.org"); err == nil {
		t.Fatal("HTTP allowed by default")
	}
}
func TestLocalPath(t *testing.T) {
	d := t.TempDir()
	file := filepath.Join(d, "file")
	if err := os.WriteFile(file, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	want, err := filepath.EvalSymlinks(file)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := ValidateLocalPath(file); err != nil || got != want {
		t.Fatalf("%s %v (want %s)", got, err, want)
	}
	if _, err := ValidateLocalPath(file + "\x00"); err == nil {
		t.Fatal("accepted NUL")
	}
}
