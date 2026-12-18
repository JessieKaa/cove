package git

import (
	"context"
	"fmt"
	"strings"
	"unicode"
)

// ValidateBranchName rejects options and refspecs before consulting Git's ref parser.
func ValidateBranchName(ctx context.Context, repoRoot, branch string) error {
	invalid := branch == "" || len(branch) > 255 || strings.HasPrefix(branch, "-") || strings.HasPrefix(branch, "refs/") || strings.HasSuffix(branch, ".") || strings.HasSuffix(branch, ".lock") || strings.Contains(branch, "..") || strings.Contains(branch, "@{") || strings.ContainsAny(branch, "~^:?*[\\")
	for _, r := range branch {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			invalid = true
		}
	}
	if invalid {
		return fmt.Errorf("invalid branch name %q", branch)
	}
	if _, err := runGit(ctx, expandHome(repoRoot), "check-ref-format", "--branch", branch); err != nil {
		return fmt.Errorf("invalid branch name %q: %w", branch, err)
	}
	return nil
}
