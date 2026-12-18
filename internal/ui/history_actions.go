package coveui

import "cove/internal/config"

func (a *App) clearSavedHistory() {
	if a.PrefsPath != "" {
		_ = config.ClearHistory(a.PrefsPath)
	}
	for _, th := range a.Threads {
		if th == nil || th.IsDemo {
			continue
		}
		th.Messages = nil
		th.Queue = nil
		th.savedMsgFP = ""
	}
	if a.PrefsPath != "" {
		a.savePreferences()
	}
	a.toast(a.t("toast.historyCleared"))
	a.markChat()
	a.markSidebar()
	a.markSettings()
}
