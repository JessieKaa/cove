package coveui

import (
	"path/filepath"
	"strings"
	"unicode"

	"cove/internal/security"
	"github.com/egoist/mygo/ui"
)

func (a *App) confirmLink(target, message string, action func()) {
	if a.linkConfirmOpen == nil {
		return
	} // no UI: fail closed
	a.linkConfirmTarget.Set(message + "\n" + target)
	a.linkConfirmAction = action
	a.linkConfirmOpen.Set(true)
}

func (a *App) renderLinkConfirmation() {
	if a.linkConfirmOpen == nil {
		return
	}
	ui.AlertDialog(a.linkConfirmOpen, "Open external target?", a.linkConfirmTarget,
		ui.AlertButton{Label: "Cancel", OnClick: func() { a.linkConfirmAction = nil }},
		ui.AlertButton{Label: "Open", OnClick: func() {
			f := a.linkConfirmAction
			a.linkConfirmAction = nil
			if f != nil {
				f()
			}
		}})
}

func hasLinkControl(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}

func safeLinkDisplay(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '\u200e' || r == '\u200f' || (r >= '\u202a' && r <= '\u202e') || (r >= '\u2066' && r <= '\u2069') {
			return '\ufffd'
		}
		return r
	}, s)
}

func (a *App) openUntrustedWebLink(raw string) {
	u, err := (security.URLPolicy{AllowHTTP: true, AllowMail: true}).ValidateWebURL(raw)
	if err != nil {
		return
	}
	// Web/mailto links are validated centrally; opening them directly keeps
	// agent Markdown links usable while blocking shell and unsafe schemes.
	a.openExternalURL(u.String())
}

func (a *App) openLocalPath(path string) {
	resolved, err := security.ValidateLocalPath(path)
	if err != nil {
		return
	}
	open := func() {
		// Refuse a changed symlink target after confirmation.
		current, err := security.ValidateLocalPath(path)
		if err != nil || current != resolved {
			return
		}
		if a.openURLFunc != nil {
			a.openURLFunc(resolved)
			return
		}
		openSystemTarget(resolved)
	}
	// Headless tests inject openURLFunc; production UI confirms local targets
	// because the associated system application may execute the file.
	if a.openURLFunc != nil || a.linkConfirmOpen == nil {
		open()
		return
	}
	a.confirmLink(safeLinkDisplay(resolved), "This path will be opened by its associated system application.", open)
}

func pathInside(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && filepath.IsLocal(rel)
}

// Reject relative traversal and any symlink that escapes the worktree. An
// explicit absolute path outside it is handled separately by confirmation.
func checkedMarkdownPath(root, path string) (string, bool, bool) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", false, false
	}
	resolved, err := security.ValidateLocalPath(abs)
	if err != nil {
		return "", false, false
	}
	if root == "" {
		return resolved, false, true
	}
	absRoot, err := filepath.Abs(expandHome(root))
	if err != nil {
		return "", false, false
	}
	realRoot, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		return "", false, false
	}
	lexical := pathInside(absRoot, abs)
	actual := pathInside(realRoot, resolved)
	if lexical && !actual {
		return "", false, false
	}
	return resolved, actual, true
}
