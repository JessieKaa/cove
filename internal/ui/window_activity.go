package coveui

import (
	"sync/atomic"
	"time"
)

// windowActivity is installed after Win is assigned. The atomics also allow the
// resident synchronization goroutine to inspect visibility without reading UI state.
type windowActivity struct {
	focused, hidden, minimized atomic.Bool
	wake                       chan struct{}
}

func (s *windowActivity) visible() bool { return s == nil || (!s.hidden.Load() && !s.minimized.Load()) }
func (s *windowActivity) interval(active time.Duration) time.Duration {
	if s == nil || s.focused.Load() {
		return active
	}
	return active * 4
}

func (a *App) ensureWindowActivity() *windowActivity {
	if a.overlaps.activity != nil || a.Win == nil {
		return a.overlaps.activity
	}
	s := &windowActivity{wake: make(chan struct{}, 1)}
	s.focused.Store(true)
	a.overlaps.activity = s
	changed := func() {
		if !s.visible() {
			if a.overlaps.timer != nil {
				a.overlaps.timer.Stop()
			}
			if a.prs.timer != nil {
				a.prs.timer.Stop()
			}
			return
		}
		a.overlaps.nextIdle = time.Time{}
		a.StartOverlapPolling()
		a.StartPRPolling()
	}
	notify := func() {
		select {
		case s.wake <- struct{}{}:
		default:
		}
		a.Win.Update(changed)
	}
	a.Win.OnFocus(func() { s.focused.Store(true); notify() })
	a.Win.OnBlur(func() { s.focused.Store(false); notify() })
	a.Win.OnHide(func() { s.hidden.Store(true); notify() })
	a.Win.OnShow(func() { s.hidden.Store(false); notify() })
	a.Win.OnMinimize(func() { s.minimized.Store(true); notify() })
	a.Win.OnRestore(func() { s.minimized.Store(false); notify() })
	return s
}
