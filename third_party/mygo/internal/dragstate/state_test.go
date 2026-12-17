package dragstate

import (
	"testing"
	"time"
)

func TestDragLifecycle(t *testing.T) {
	var d Drag
	d.Start()
	if d.Move(20, 20, true, true) {
		t.Fatal("drag without press")
	}
	d.Press(100, 100, true)
	d.Start()
	if d.Move(107, 100, true, true) {
		t.Fatal("below threshold")
	}
	if !d.Move(108, 100, true, true) {
		t.Fatal("threshold not reached")
	}
	if d.Move(120, 100, true, true) {
		t.Fatal("drag fired twice")
	}
	d.Press(100, 100, true)
	d.Start()
	d.Cancel()
	if d.Move(500, 500, true, true) {
		t.Fatal("released drag fired")
	}
	d.Press(100, 100, true)
	d.Start()
	d.Press(200, 200, true)
	if d.Move(500, 500, true, true) {
		t.Fatal("new press inherited drag")
	}
	d.Start()
	if d.Move(200, 200, true, true) {
		t.Fatal("root position unchanged after surface jump")
	}
	if d.Move(500, 500, false, true) {
		t.Fatal("coordinate space changed")
	}
	d.Press(0, 0, false)
	d.Start()
	if d.Move(9, 0, false, false) {
		t.Fatal("button up")
	}
}

func TestToggle(t *testing.T) {
	var s Toggle
	now := time.Unix(100, 0)
	if !s.Next(false, now) {
		t.Fatal("maximize")
	}
	if s.Next(false, now.Add(time.Millisecond)) {
		t.Fatal("stale state must toggle pending target")
	}
	s.Observe(true, now.Add(2*time.Millisecond)) // old acknowledgement, not current target
	if !s.Next(true, now.Add(3*time.Millisecond)) {
		t.Fatal("old acknowledgement cleared pending")
	}
	s.Observe(true, now.Add(4*time.Millisecond))
	if s.Next(true, now.Add(5*time.Millisecond)) {
		t.Fatal("confirmed state")
	}
	if s.Next(false, now.Add(time.Second)) != true {
		t.Fatal("timeout must use actual state")
	}
	s.Reset()
	if s.Next(true, now) {
		t.Fatal("reset")
	}
}

func TestToggleExpiryAndConfirmation(t *testing.T) {
	now := time.Unix(100, 0)
	var s Toggle
	s.Next(false, now)
	s.Observe(false, now.Add(299*time.Millisecond))
	if !s.pending {
		t.Fatal("opposite state must not confirm")
	}
	s.Observe(false, now.Add(300*time.Millisecond))
	if s.pending {
		t.Fatal("deadline must expire pending state")
	}
	s.Next(false, now)
	s.Observe(true, now.Add(time.Millisecond))
	if s.pending {
		t.Fatal("target state must confirm")
	}
	s.Next(true, now)
	s.Reset()
	if s.pending {
		t.Fatal("reset must clear pending state")
	}
}
