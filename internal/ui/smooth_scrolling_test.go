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

func TestSmoothScrollingSettingsSwitch(t *testing.T) {
	app, tester := newHeadlessApp(false, "en")
	defer app.Close()
	app.PrefsPath = t.TempDir() + "/preferences.json"
	app.OpenSettings()
	app.SettingsSection = settingsSecAppearance
	app.SettingsSearch = ""
	app.markSettings()
	tester.Frame()
	if !app.SmoothScrolling {
		t.Fatal("expected smooth scrolling enabled by default")
	}
	if err := tester.Click("Toggle Smooth scrolling"); err != nil {
		t.Fatalf("toggle smooth scrolling: %v", err)
	}
	if app.SmoothScrolling {
		t.Fatal("expected smooth scrolling disabled after switch click")
	}
	app.ensureSignals()
	app.syncScalarSignalsScope(true)
	if app.sig.smoothScrolling.Peek() {
		t.Fatal("expected smooth scrolling UI signal to stay in sync")
	}
	// Toggling back restores the default behavior.
	if err := tester.Click("Toggle Smooth scrolling"); err != nil {
		t.Fatalf("toggle smooth scrolling back: %v", err)
	}
	if !app.SmoothScrolling {
		t.Fatal("expected smooth scrolling enabled after second switch click")
	}
}
