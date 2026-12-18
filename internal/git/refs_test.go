package git

import (
	"context"
	"strings"
	"testing"
)

func TestValidateBranchName(t *testing.T) {
	repo := initSyntheticRepo(t)
	for _, branch := range []string{"main", "feature/foo-bar", "a.b"} {
		if err := ValidateBranchName(context.Background(), repo, branch); err != nil {
			t.Errorf("valid %q: %v", branch, err)
		}
	}
	for _, branch := range []string{"", "-u", "a..b", "a@{b", "a b", "a:b", "a~b", "a^b", "a?b", "a*b", "a[b", `a\b`, "a\nb", "a.lock", "refs/heads/main", "@{-1}", "a/.hidden", strings.Repeat("x", 256)} {
		if err := ValidateBranchName(context.Background(), repo, branch); err == nil {
			t.Errorf("accepted %q", branch)
		}
		if _, _, err := CommitWithPushStatus(context.Background(), repo, branch, "test", true); err == nil {
			t.Errorf("commit accepted %q", branch)
		}
	}
}
