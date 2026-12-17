package coveui

import (
	"fmt"
	"testing"

	"cove/internal/config"
	"github.com/egoist/mygo/ui"
)

func TestCompactWindowRendersBothThemes(t *testing.T) {
	for _, mode := range []int{1, 2} {
		t.Run(fmt.Sprint(mode), func(t *testing.T) {
			app := NewApp()
			app.DisableLiveTerminal()
			app.ThemeMode = mode
			app.FontSize = 13 // Assert breakpoints in content DIPs without zoom.
			tester := ui.NewTester(app.View, 600, 320)
			tester.SetLocale("en")
			app.recordNav("test-history")
			app.recordNav("test-current")
			app.Sync()
			tester.Frame()
			img := tester.Image()
			if img == nil || img.Bounds().Dx() != 600 || img.Bounds().Dy() != 320 {
				t.Fatal("unexpected compact frame")
			}
			if _, ok := tester.Find("Back"); ok {
				t.Fatal("secondary history controls should be hidden in narrow windows")
			}
			tester.Resize(760, 320)
			tester.Frame()
			if _, ok := tester.Find("Back"); !ok {
				t.Fatal("history controls should return at 760px")
			}
			tester.Resize(600, 320)
			if _, ok := tester.Find("Back"); ok {
				t.Fatal("history controls should disappear below 760px")
			}
			app.ToggleSidebar()
			tester.Frame()
			if !app.SidebarHidden {
				t.Fatal("manual sidebar toggle failed")
			}
			tester.Resize(1320, 840)
			img = tester.Image()
			if img == nil || img.Bounds().Dx() != 1320 || img.Bounds().Dy() != 840 {
				t.Fatal("unexpected restored frame")
			}
			if !app.SidebarHidden {
				t.Fatal("resizing changed the manual sidebar choice")
			}
		})
	}
}

func TestCompactSettingsAndTray(t *testing.T) {
	for _, mode := range []int{1, 2} {
		t.Run(fmt.Sprint(mode), func(t *testing.T) {
			app := NewApp()
			app.DisableLiveTerminal()
			app.ThemeMode = mode
			tester := ui.NewTester(app.View, 600, 320)
			tester.SetLocale("en")
			app.ToggleTerminalTray()
			tester.Frame()
			if !app.activeTab().ShowTray || !tester.HasText("libghostty-vt") {
				t.Fatal("terminal tray did not open")
			}
			app.ToggleSettings()
			tester.Frame()
			if err := tester.Click("Appearance"); err != nil {
				t.Fatalf("select settings section: %v", err)
			}
			if app.SettingsSection != settingsSecAppearance {
				t.Fatal("settings navigation did not update")
			}
			tester.Scroll(ui.Point{X: 500, Y: 250}, 0, 200)
			tester.Resize(1320, 840)
			if app.SettingsSection != settingsSecAppearance || !app.ShowSettings {
				t.Fatal("resizing lost settings state")
			}
		})
	}
}

func TestCompactTerminalTrayHeight(t *testing.T) {
	for _, tc := range []struct{ height, want float32 }{{320, 128}, {519, 207.6}, {520, 200}, {840, 200}} {
		if got := terminalTrayHeight(tc.height); got != tc.want {
			t.Errorf("height %v: got %v, want %v", tc.height, got, tc.want)
		}
	}
}

func TestCompactOnboardingScroll(t *testing.T) {
	mockCLIPath(t)
	for _, mode := range []int{1, 2} {
		t.Run(fmt.Sprint(mode), func(t *testing.T) {
			app := NewApp()
			app.DisableLiveTerminal()
			app.ApplyPreferences("", config.DefaultPreferences())
			app.RefreshCLIStatus()
			app.ThemeMode = mode
			tester := ui.NewTester(app.View, 600, 320)
			tester.SetLocale("en")
			// The card can exceed the short viewport; scrolling must expose its action.
			tester.Scroll(ui.Point{X: 560, Y: 280}, 0, 600)
			if err := tester.Click("Continue"); err != nil {
				t.Fatalf("continue from compact onboarding: %v", err)
			}
			if app.OnboardingStep != 1 {
				t.Fatal("continue did not advance onboarding")
			}
		})
	}
}

func TestCompactDiffOverlayWidth(t *testing.T) {
	for _, tc := range []struct {
		viewport, want float32
	}{
		{600, 420}, {800, 560}, {999, 560}, {400, 360}, {300, 276}, {0, 480},
	} {
		if got := diffOverlayWidth(tc.viewport); got != tc.want {
			t.Errorf("diffOverlayWidth(%v) = %v, want %v", tc.viewport, got, tc.want)
		}
	}
}

func TestCompactCommandPaletteFitsShortWindow(t *testing.T) {
	app := NewApp()
	app.DisableLiveTerminal()
	app.ThemeMode = 2
	tester := ui.NewTester(app.View, 600, 320)
	tester.SetLocale("en")
	app.OpenCommandPalette()
	app.Sync()
	tester.Frame()
	if !tester.HasText("New Chat / Worktree") {
		t.Fatal("command palette did not render its actions in a short window")
	}
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if tester.HasText("New Chat / Worktree") {
		t.Fatal("command palette did not close on Escape")
	}
}
