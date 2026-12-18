package coveui

import (
	"context"
	"fmt"
	"strings"

	"cove/internal/security"
	"cove/internal/workspace"

	"github.com/egoist/mygo/ui"
)

// inspectActiveSetupScript runs only after an explicit user click on the
// settings action; it never executes repository code on its own.
func (a *App) inspectActiveSetupScript() {
	th := a.activeThread()
	if th == nil || strings.TrimSpace(th.WorktreePath) == "" {
		a.toast(a.t("setup.noScript"))
		return
	}
	repoRoot := ""
	for _, r := range a.Repos {
		if r.ID == th.RepoID {
			repoRoot = r.Path
			break
		}
	}
	script, err := workspace.InspectSetupScript(repoRoot, th.WorktreePath)
	if err != nil || script == nil {
		a.toast(a.t("setup.noScript"))
		return
	}
	a.setupConfirmScript = script
	body := fmt.Sprintf("%s\n\n%s", a.t("setup.confirmBody"), script.AbsPath)
	if strings.TrimSpace(script.Preview) != "" {
		body += "\n\n" + script.Preview
	}
	if a.setupConfirmBody != nil {
		a.setupConfirmBody.Set(body)
	}
	if a.setupConfirmOpen != nil {
		a.setupConfirmOpen.Set(true)
	}
}

func (a *App) renderSetupConfirmation() {
	if a.setupConfirmOpen == nil || a.setupConfirmBody == nil {
		return
	}
	ui.AlertDialog(a.setupConfirmOpen, a.t("setup.confirmTitle"), a.setupConfirmBody,
		ui.AlertButton{Label: a.t("setup.cancel"), OnClick: func() {
			a.setupConfirmScript = nil
		}},
		ui.AlertButton{Label: a.t("setup.run"), OnClick: func() {
			script := a.setupConfirmScript
			a.setupConfirmScript = nil
			if script != nil {
				a.runSetupScriptAsync(*script)
			}
		}},
	)
}

type setupResult struct {
	threadID string
	output   string
	err      error
}

func (a *App) runSetupScriptAsync(script workspace.SetupScript) {
	threadID := a.ActiveThreadID
	go func() {
		out, err := workspace.RunSetupScript(context.Background(), script)
		res := setupResult{threadID: threadID, output: security.SecretText(out), err: err}
		a.postOnUI(func() {
			if th := a.threadByID(res.threadID); th != nil {
				if strings.TrimSpace(res.output) != "" {
					th.TerminalLogs = append(th.TerminalLogs, res.output)
				}
				if res.err != nil {
					a.toast(a.tf("toast.agentError", map[string]any{"err": security.SecretText(res.err.Error())}))
				} else {
					a.toast(a.t("setup.completed"))
				}
				a.markChat()
			}
		})
	}()
}
