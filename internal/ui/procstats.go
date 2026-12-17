package coveui

import (
	"context"
	"sync"

	"cove/internal/procstats"
)

// terminalProcStats coordinates deferred PTY startup with exit, including a
// close racing the terminal's background registration. No process arguments are kept.
type terminalProcStats struct {
	mu     sync.Mutex
	handle *procstats.Handle
	exited bool
	label  string
}

func (t *terminalProcStats) started(pid int) { t.register(pid) }
func (t *terminalProcStats) register(pid int) {
	h := procstats.Default.Register(pid, pid, procstats.Labels{Kind: "terminal", Label: t.label})
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.exited {
		h.Finish(nil)
	} else {
		t.handle = h
	}
}
func (t *terminalProcStats) exit(int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.exited = true
	t.handle.Finish(nil)
	t.handle = nil
}
func terminalProcCallbacks(label string) (func(int), func(int)) {
	if !procstats.Enabled() {
		return nil, nil
	}
	t := &terminalProcStats{label: label}
	return t.started, t.exit
}

// StartProcStats starts once, after the resident lease is serving. Collection
// and resident requests run away from the UI frame and stop at App.Close.
func (a *App) StartProcStats() {
	if !procstats.Enabled() {
		return
	}
	a.procStatsOnce.Do(func() {
		var fetch procstats.ResidentSnapshot
		if a.resident != nil && a.resident.lease != nil {
			lease := a.resident.lease
			fetch = func(ctx context.Context) (procstats.Snapshot, error) { return lease.ProcStats(ctx) }
		}
		procstats.Start(a.lifecycleContext(), procstats.Default, fetch, nil)
	})
}
