package main

import (
	"sync"
	"time"

	"github.com/egoist/mygo"
)

// minimumWindowSize uses display work-area dimensions in DIPs. An unavailable
// work area falls back to the previous, conservative minimum for that axis.
func minimumWindowSize(width, height int) (int, int) {
	axis := func(size, floor, preferred int) int {
		if size <= 0 {
			return preferred
		}
		return min(preferred, max(floor, size*48/100-8))
	}
	return axis(width, 600, 880), axis(height, 320, 580)
}

// trackWindowMinimum coalesces native geometry events and performs all display
// queries and window operations on the UI thread. Closing invalidates queued work.
func trackWindowMinimum(win *mygo.Window, initialW, initialH int) {
	var mu sync.Mutex
	var timer *time.Timer
	closed := false
	generation := uint64(0)
	lastW, lastH := initialW, initialH
	schedule := func() {
		mu.Lock()
		defer mu.Unlock()
		if closed {
			return
		}
		generation++
		current := generation
		if timer != nil {
			timer.Stop()
		}
		timer = time.AfterFunc(200*time.Millisecond, func() {
			win.Update(func() {
				mu.Lock()
				valid := !closed && generation == current
				mu.Unlock()
				if !valid {
					return
				}
				display := mygo.Screen.DisplayMatching(win.Bounds())
				w, h := minimumWindowSize(display.WorkArea.Width, display.WorkArea.Height)
				if w != lastW || h != lastH {
					// Record first: a synchronous resize callback must not recurse.
					lastW, lastH = w, h
					win.SetMinimumSize(w, h)
				}
			})
		})
	}
	win.OnMove(schedule)
	win.OnResize(schedule)
	win.OnRestore(schedule)
	offDisplays := mygo.Screen.OnDisplaysChanged(schedule)
	win.OnClosed(func() {
		mu.Lock()
		closed = true
		if timer != nil {
			timer.Stop()
		}
		mu.Unlock()
		offDisplays()
	})
	schedule()
}
