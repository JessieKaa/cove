package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ExpandHomePath expands a leading "~" or "~/" into the user's home directory.
// Other paths are returned with surrounding whitespace trimmed.
func ExpandHomePath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return p
	}
	if p == "~" {
		return home
	}
	if strings.HasPrefix(p, "~/") || (os.PathSeparator == '\\' && strings.HasPrefix(p, `~\`)) {
		return filepath.Join(home, p[2:])
	}
	return p
}

// ResolveQuickChatDir returns an existing absolute directory for a quick chat.
// Precedence is explicit thread directory, configured default directory, then
// the user's home directory. Empty inputs fall through; non-empty values must
// resolve to an existing directory and are validated before use.
func ResolveQuickChatDir(explicit, configured string) (string, error) {
	raw := strings.TrimSpace(explicit)
	source := "explicit"
	if raw == "" {
		raw = strings.TrimSpace(configured)
		source = "configured default"
	}
	if raw == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("resolve quick chat directory (user home): %w", err)
		}
		home = strings.TrimSpace(home)
		if home == "" {
			return "", fmt.Errorf("resolve quick chat directory (user home): empty home directory")
		}
		raw = home
		source = "user home"
	}
	expanded := ExpandHomePath(raw)
	if !filepath.IsAbs(expanded) {
		return "", fmt.Errorf("quick chat directory %q (%s) must be an absolute path or start with ~", raw, source)
	}
	abs := filepath.Clean(expanded)
	info, err := os.Stat(abs)
	if err != nil {
		return "", fmt.Errorf("quick chat directory %q (%s): %w", raw, source, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("quick chat directory %q (%s) is not a directory", raw, source)
	}
	return abs, nil
}
