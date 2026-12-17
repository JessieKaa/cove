package coveui

// setTUIEnabled changes only session TUI mode, not chat runs or the terminal tray.
func (a *App) setTUIEnabled(on bool) {
	if a.TUIEnabled == on {
		return
	}
	a.TUIEnabled = on
	if !on {
		a.closeAllTUIModes()
	}
	a.savePreferences()
	a.markScreen()
	a.markChat()
	a.markSettings()
	a.markOverlays()
}

func (a *App) closeAllTUIModes() {
	for _, pane := range a.Panes {
		if pane == nil {
			continue
		}
		for _, tab := range pane.Tabs {
			if tab == nil {
				continue
			}
			tab.ViewMode = 0
			if tab.viewModeSig != nil {
				tab.viewModeSig.Set(0)
			}
			if tab.sessionLinkOpen != nil {
				tab.sessionLinkOpen.Set(false)
			}
		}
	}
	var threads []*Thread
	for _, th := range a.Threads {
		if th != nil && (th.AgentTerm != nil || th.cancelTUIStart != nil || th.tuiUsed) {
			threads = append(threads, th)
		}
	}
	for _, th := range threads {
		// closeAgentTUI cancels pending transcript loads, so start the final
		// asynchronous capture after closing, not before it.
		th.closeAgentTUI()
		a.syncThreadFromTUIAsync(th, false)
	}
}
