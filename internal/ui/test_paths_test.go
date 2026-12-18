package coveui

import (
	"path/filepath"
	"testing"
)

// resolvedTestPath canonicalizes a path so expectations match the app's
// symlink-resolved paths on macOS (/private/var) and Windows short names.
func resolvedTestPath(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	return path
}

func canonicalTempDir(t *testing.T) string {
	t.Helper()
	return resolvedTestPath(t.TempDir())
}
