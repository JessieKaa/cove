// Package dragstate contains the platform-independent parts of window gestures.
package dragstate

import "time"

// Drag binds a delayed drag to one press and its coordinate space.
type Drag struct {
	pressed, pending, root bool
	x, y                   float64
}

func (d *Drag) Press(x, y float64, root bool) { *d = Drag{pressed: true, x: x, y: y, root: root} }
func (d *Drag) Start()                        { d.pending = d.pressed }
func (d *Drag) Cancel()                       { *d = Drag{} }
func (d *Drag) Pending() bool                 { return d.pending }

// Move consumes a drag once the threshold is met. A change of coordinate
// space cannot safely be compared and cancels the press instead.
func (d *Drag) Move(x, y float64, root, down bool) bool {
	if !d.pending {
		return false
	}
	if !down || root != d.root {
		d.Cancel()
		return false
	}
	dx, dy := x-d.x, y-d.y
	if dx*dx+dy*dy < 64 {
		return false
	}
	d.pending = false
	return true
}

// Toggle tracks an asynchronous maximize request until confirmed or expired.
type Toggle struct {
	pending, target bool
	deadline        time.Time
}

func (t *Toggle) Next(actual bool, now time.Time) bool {
	if t.pending && now.Before(t.deadline) {
		actual = t.target
	}
	t.target, t.pending, t.deadline = !actual, true, now.Add(300*time.Millisecond)
	return t.target
}
func (t *Toggle) Observe(actual bool, now time.Time) {
	if t.pending && (actual == t.target || !now.Before(t.deadline)) {
		t.pending = false
	}
}
func (t *Toggle) Reset() { *t = Toggle{} }
