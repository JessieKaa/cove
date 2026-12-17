package coveui

import (
	"context"
	"strings"
	"time"

	"cove/internal/agent"
)

func (a *App) syncPiLease() {
	ctl, ok := a.Runner.(agent.PiController)
	if !ok {
		a.piLeaseThread = ""
		return
	}
	var th *Thread
	if len(a.Panes) > 0 {
		if tab := a.focusedPane().currentTab(); tab != nil {
			th = a.threadByID(tab.ThreadID)
		}
	}
	id := ""
	if th != nil && th.Provider == ProviderPi {
		id = th.ID
	}
	if a.piLeaseThread != id {
		if a.piLeaseThread != "" {
			ctl.PiSetLease(a.piLeaseThread, false)
		}
		a.piLeaseThread = id
		if id != "" {
			ctl.PiSetLease(id, true)
		}
	}
	if id != "" {
		ctl.PiTouch(a.piRef(th))
	}
}

func (a *App) piRef(th *Thread) agent.PiSessionRef {
	return agent.PiSessionRef{ThreadID: th.ID, Workdir: a.effectiveWorkDir(th), SessionID: th.SessionID, Model: th.ModelID, ThinkingLevel: th.Effort}
}

func piModelChoices(models []agent.PiModel) []agent.ModelChoice {
	out := make([]agent.ModelChoice, 0, len(models))
	for _, m := range models {
		if m.ID == "" || m.Provider == "" {
			continue
		}
		id := m.Provider + "/" + m.ID
		label := m.Name
		if label == "" {
			label = id
		}
		ch := agent.ModelChoice{ID: id, Label: label, IconKind: "pi"}
		if m.Reasoning {
			for _, level := range []string{"off", "minimal", "low", "medium", "high", "xhigh"} {
				ch.Efforts = append(ch.Efforts, agent.EffortOption{Level: level, Label: level})
			}
		}
		out = append(out, ch)
	}
	return out
}

func (a *App) loadPiModels(th *Thread) {
	ctl, ok := a.Runner.(agent.PiController)
	if !ok || th == nil || th.Provider != ProviderPi || th.piModelsLoading {
		return
	}
	th.piModelsLoading = true
	ref := a.piRef(th)
	go func() {
		ctx, cancel := context.WithTimeout(a.lifecycleContext(), 20*time.Second)
		defer cancel()
		models, err := ctl.PiAvailableModels(ctx, ref)
		a.postOnUI(func() {
			th.piModelsLoading = false
			if a.threadByID(ref.ThreadID) != th || th.Provider != ProviderPi {
				return
			}
			if err == nil && len(models) > 0 {
				th.piModels = models
			} else {
				a.refreshModelsAsync(ProviderPi, "")
			}
			a.markOverlays()
		})
	}()
}

// Model operations are serialized per thread, so rapid selections cannot arrive out of order.
func (a *App) setPiModelAsync(th *Thread, modelID, effort string) {
	ctl, ok := a.Runner.(agent.PiController)
	if !ok || th == nil || th.Provider != ProviderPi {
		return
	}
	ref := a.piRef(th)
	oldModel, oldEffort := th.ModelID, th.Effort
	var provider, id string
	for _, m := range th.piModels {
		if m.Provider+"/"+m.ID == modelID {
			provider, id = m.Provider, m.ID
			break
		}
	}
	if provider == "" {
		provider, id, _ = strings.Cut(modelID, "/")
	}
	th.piModelSequence++
	seq := th.piModelSequence
	previous := th.piControlTail
	done := make(chan struct{})
	th.piControlTail = done
	ctx := a.lifecycleContext()
	go func() {
		defer close(done)
		if previous != nil {
			select {
			case <-previous:
			case <-ctx.Done():
				return
			}
		}
		ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
		defer cancel()
		var err error
		if modelID != oldModel && provider != "" && id != "" {
			err = ctl.PiSetModel(ctx, ref, provider, id)
		}
		if err == nil && effort != "" && (effort != oldEffort || modelID != oldModel) {
			// Both RPCs target the same worker identity; the pool keys include the
			// original model and thinking values until the operation completes.
			err = ctl.PiSetThinkingLevel(ctx, ref, effort)
		}
		ref.Model, ref.ThinkingLevel = modelID, effort
		ctl.PiTouch(ref)
		if err != nil {
			a.postOnUI(func() {
				if a.threadByID(ref.ThreadID) == th && th.piModelSequence == seq {
					a.toast(a.tf("pi.controlError", map[string]any{"error": err.Error()}))
				}
			})
		}
	}()
}
