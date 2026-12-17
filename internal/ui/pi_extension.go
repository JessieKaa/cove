package coveui

import (
	"sort"
	"strings"

	"cove/internal/agent"
)

// applyPiExtensionUI only modifies ephemeral UI state, never the saved title or draft.
func (a *App) applyPiExtensionUI(th *Thread, ev *agent.ExtensionUIMessage) {
	if th == nil || ev == nil {
		return
	}
	switch ev.Method {
	case "notify":
		if ev.Message != "" {
			th.piNotice, th.piNoticeLevel = ev.Message, strings.ToLower(ev.Level)
			a.pendingToast = ev.Message
		}
	case "setStatus":
		if ev.StatusKey == "" {
			return
		}
		if ev.Text == "" {
			delete(th.piStatuses, ev.StatusKey)
		} else {
			if th.piStatuses == nil {
				th.piStatuses = make(map[string]string)
			}
			th.piStatuses[ev.StatusKey] = ev.Text
		}
	case "setTitle":
		th.piTitle = ev.Title
	case "set_editor_text":
		if ev.Text == "" {
			return
		}
		for _, pane := range a.Panes {
			for _, tab := range pane.Tabs {
				if tab.ThreadID != th.ID {
					continue
				}
				sig := tab.ensureComposerSig()
				if sig.Peek() != "" || tab.ComposerInput != "" {
					a.pendingToast = a.t("pi.draftPreserved")
					return
				}
				tab.ComposerInput = ev.Text
				sig.Set(ev.Text)
				return
			}
		}
	case "setWidget": // Arbitrary extension widgets are deliberately ignored.
	}
}

func (a *App) piHeaderChips(th *Thread) []string {
	if th == nil || th.Provider != ProviderPi {
		return nil
	}
	var chips []string
	if st := th.piState; st != nil {
		model := st.ModelName
		if model == "" {
			model = st.ModelID
		}
		if model != "" {
			chips = append(chips, model)
		}
		if st.ThinkingLevel != "" {
			chips = append(chips, a.localizedEffortLabel(st.ThinkingLevel, st.ThinkingLevel))
		}
		if st.IsCompacting {
			chips = append(chips, a.t("pi.compacting"))
		}
		if st.PendingMessageCount > 0 {
			chips = append(chips, a.tf("pi.queued", map[string]any{"count": st.PendingMessageCount}))
		}
	}
	keys := make([]string, 0, len(th.piStatuses))
	for key := range th.piStatuses {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if s := th.piStatuses[key]; s != "" {
			chips = append(chips, s)
		}
	}
	if strings.TrimSpace(th.piTitle) != "" {
		chips = append(chips, th.piTitle)
	}
	// Keep room for the composer and thread controls in narrow split panes.
	if len(chips) > 5 {
		chips = chips[:5]
	}
	for i, chip := range chips {
		chips[i] = truncateRunes(chip, 28)
	}
	return chips
}
