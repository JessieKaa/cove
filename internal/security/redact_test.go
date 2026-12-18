package security

import (
	"strings"
	"testing"
)

func TestSecretText(t *testing.T) {
	for _, s := range []string{"https://user:pass@example.test/x", "Authorization: Bearer test-secret", "X-Api-Key: abc123", "Cookie: session=abc", "API_TOKEN=hello", "ghp_abcdefghijklmnopqrstuvwxyz123456", "AKIA1234567890123456", "sk-ant-abcdefghijklmnop1234", "xoxb-123456789012-abcdef", "-----BEGIN PRIVATE KEY-----\nsecret\n-----END PRIVATE KEY-----"} {
		got := SecretText(s)
		if got == s {
			t.Errorf("not redacted: %q", s)
		}
	}
	for _, s := range []string{"normal code", "token := compute()", "https://example.test/path"} {
		if SecretText(s) != s {
			t.Errorf("false positive: %q", s)
		}
	}
	if got := SanitizeDisplay("a\u202eb"); got != `a\u202Eb` {
		t.Fatal(got)
	}
}
func TestDisplayPath(t *testing.T) {
	if got := DisplayPath("/tmp/work/a", "/tmp/work"); got != "a" {
		t.Fatal(got)
	}
	if strings.Contains(DisplayPath("/tmp/work2/a", "/tmp/work"), "../") {
		t.Fatal("outside path made relative")
	}
}
