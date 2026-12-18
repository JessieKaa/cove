package coveui

import (
	"testing"

	"cove/internal/config"
)

func TestSmoothScrollingPreferences(t *testing.T) {
	a := NewApp()
	if !a.SmoothScrolling {
		t.Fatal("new app should default to smooth scrolling")
	}
	a.ApplySmoothScrolling() // Safe before a window exists.
	a.ApplyPreferences("", config.Preferences{})
	if !a.SmoothScrolling {
		t.Fatal("legacy preferences should default to smooth scrolling")
	}
	a.ensureSignals()
	off := false
	a.ApplyPreferences("", config.Preferences{SmoothScrolling: &off})
	a.syncScalarSignals()
	if a.SmoothScrolling || a.sig.smoothScrolling.Peek() {
		t.Fatal("disabled preference should update app and signal")
	}
	on := true
	a.ApplyPreferences("", config.Preferences{SmoothScrolling: &on})
	a.syncScalarSignals()
	if !a.SmoothScrolling || !a.sig.smoothScrolling.Peek() {
		t.Fatal("enabled preference should update app and signal")
	}
}
