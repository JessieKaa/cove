package coveui

import (
	"context"
	"strings"
	"time"

	"cove/internal/agent"
	"cove/internal/components"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (a *App) piSessionAction(th *Thread, method, name string) {
	ctl, ok := a.Runner.(agent.PiController)
	if !ok || th == nil || th.Provider != ProviderPi {
		return
	}
	ref := a.piRef(th)
	params := map[string]any(nil)
	if method == "set_session_name" {
		params = map[string]any{"name": name}
	}
	go func() {
		ctx, cancel := context.WithTimeout(a.lifecycleContext(), 25*time.Second)
		defer cancel()
		result, err := ctl.PiRunAction(ctx, ref, method, params)
		a.postOnUI(func() {
			if a.threadByID(ref.ThreadID) != th || th.Provider != ProviderPi {
				return
			}
			if err != nil {
				a.toast(a.tf("pi.controlError", map[string]any{"error": err.Error()}))
				return
			}
			if method == "set_session_name" {
				th.piTitle = name
				if a.canSyncSignals() {
					bumpSig(th.sessionRev)
				}
				return
			}
			if strings.TrimSpace(result) != "" {
				a.toast(truncateRunes(result, 500))
			}
		})
	}()
}

func (a *App) renderPiSessionControls(pal components.Palette, pane *ChatPane, tab *ChatTab, th *Thread) {
	if th.Provider != ProviderPi {
		return
	}
	if _, ok := a.Runner.(agent.PiController); !ok {
		return
	}
	if th.piRenameOpen == nil {
		th.piRenameOpen = ui.NewSignal(false)
		th.piRenameDraft = ui.NewSignal("")
	}
	components.IconButton(pal, a.t("pi.session.rename"), icons.edit, false).Key("pi-session-rename-" + tab.ID).OnClick(func() { th.piRenameDraft.Set(th.piTitle); th.piRenameOpen.Set(true) })
	components.IconButton(pal, a.t("pi.session.stats"), icons.info, false).Key("pi-session-stats-" + tab.ID).OnClick(func() { a.piSessionAction(th, "get_session_stats", "") })
	components.Modal(pal, th.piRenameOpen, 360, a.t("pi.session.rename"), func() {
		submit := func() {
			name := strings.TrimSpace(th.piRenameDraft.Peek())
			if name == "" {
				return
			}
			th.piRenameOpen.Set(false)
			a.piSessionAction(th, "set_session_name", name)
		}
		components.TextField(pal, "pi-session-name-"+tab.ID, th.piRenameDraft, a.t("pi.session.name")).OnSubmit(submit)
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
			components.SecondaryButton(pal, a.t("rename.cancel"), nil).OnClick(func() { th.piRenameOpen.Set(false) })
			components.PrimaryButton(pal, a.t("rename.save"), nil).OnClick(submit)
		})
	})
}
