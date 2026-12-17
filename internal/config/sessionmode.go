package config

import "strings"

// Default new-session modes persisted in Preferences.DefaultSessionMode.
const (
	SessionModeWorktree         = "worktree"
	SessionModeExistingWorktree = "existing_worktree"
	SessionModeMain             = "main"
	SessionModeQuick            = "quick"
)

// NormalizeSessionMode maps persisted or user-provided values onto one of the
// four supported default new-session modes. Empty and unknown values fall back
// to worktree, preserving the historical default behavior.
func NormalizeSessionMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "worktree", "new_worktree", "new-worktree", "new":
		return SessionModeWorktree
	case "existing", "existing_worktree", "existing-worktree":
		return SessionModeExistingWorktree
	case "main", "main_dir", "main-dir", "main_repo", "main-repo", "folder":
		return SessionModeMain
	case "quick", "quick_chat", "quick-chat":
		return SessionModeQuick
	default:
		return SessionModeWorktree
	}
}
