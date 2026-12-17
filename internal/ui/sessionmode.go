package coveui

import "cove/internal/config"

func sessionModeFromPreference(raw string) NewSessionMode {
	switch config.NormalizeSessionMode(raw) {
	case config.SessionModeExistingWorktree:
		return NewSessionExistingWorktree
	case config.SessionModeMain:
		return NewSessionMainRepo
	case config.SessionModeQuick:
		return NewSessionQuick
	default:
		return NewSessionWorktree
	}
}

func sessionModePreference(mode NewSessionMode) string {
	switch mode {
	case NewSessionExistingWorktree:
		return config.SessionModeExistingWorktree
	case NewSessionMainRepo:
		return config.SessionModeMain
	case NewSessionQuick:
		return config.SessionModeQuick
	default:
		return config.SessionModeWorktree
	}
}

func (a *App) defaultSessionMode() NewSessionMode {
	return sessionModeFromPreference(a.DefaultSessionMode)
}
