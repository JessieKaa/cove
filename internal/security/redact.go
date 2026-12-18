package security

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
)

var (
	urlCredentials = regexp.MustCompile(`(?i)(https?://)[^\s/@]+@`)
	headers        = regexp.MustCompile(`(?im)\b(authorization\s*:\s*bearer\s+|x-api-key\s*:\s*|cookie\s*:\s*)[^\r\n]+`)
	tokens         = regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9_]{20,}|github_pat_[A-Za-z0-9_]{20,}|AKIA[A-Z0-9]{16}|sk-(?:ant-)?[A-Za-z0-9_-]{16,}|xox[baprs]-[A-Za-z0-9-]{10,})\b`)
	privateKey     = regexp.MustCompile(`(?s)-----BEGIN (?:[A-Z0-9 ]+ )?PRIVATE KEY-----.*?-----END (?:[A-Z0-9 ]+ )?PRIVATE KEY-----`)
	assignments    = regexp.MustCompile(`(?i)\b([A-Z_][A-Z0-9_]*(?:TOKEN|SECRET|PASSWORD|API_KEY|PRIVATE_KEY|CREDENTIAL)[A-Z0-9_]*\s*=\s*)(?:"[^"]*"|'[^']*'|[^\s;&]+)`)
)

// SecretText removes high-confidence credentials, not arbitrary personal data.
func SecretText(s string) string {
	s = privateKey.ReplaceAllString(s, "[REDACTED PRIVATE KEY]")
	s = urlCredentials.ReplaceAllString(s, "${1}[REDACTED]@")
	s = headers.ReplaceAllString(s, "${1}[REDACTED]")
	s = tokens.ReplaceAllString(s, "[REDACTED]")
	return SecretValue(s)
}
func SecretValue(s string) string { return assignments.ReplaceAllString(s, "${1}[REDACTED]") }

func DisplayPath(path, worktree string) string {
	if worktree != "" {
		if rel, err := filepath.Rel(worktree, path); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel) {
			return SanitizeDisplay(rel)
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if rel, err := filepath.Rel(home, path); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel) {
			path = filepath.Join("~", rel)
		}
	}
	return SanitizeDisplay(path)
}
func SanitizeDisplay(s string) string {
	var b strings.Builder
	for _, r := range s {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf) {
			fmt.Fprintf(&b, "\\u%04X", r)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}
