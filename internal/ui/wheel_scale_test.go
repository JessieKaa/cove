package coveui

import (
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestListWheelScale(t *testing.T) {
	for _, tc := range []struct {
		name        string
		scale, want float32
	}{
		{"half", .5, 20}, {"unset", 0, 40}, {"default-zero", 0, 40}, {"negative", -1, 40},
		{"small-clamped", .01, 10}, {"large-clamped", 9, 160},
		{"nan", float32(math.NaN()), 40}, {"infinity", float32(math.Inf(1)), 40},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := ui.NewScrollState()
			items := make([]int, 100)
			for i := range items {
				items[i] = i
			}
			var list *ui.ListElement[int, int]
			tt := ui.NewTester(func() {
				list = ui.List(items, func(i int) int { return i }, func(i int, _ ui.ListRow) { ui.Text(fmt.Sprint(i)) }).RowHeight(40)
				if tc.name != "unset" {
					list.WheelScale(tc.scale)
				}
				list.Style(style.Width(style.Fill), style.Height(style.Fill)).TrackScroll(st)
			}, 300, 200)
			tt.Frame()
			p := ui.Point{X: 150, Y: 100}
			tt.Wheel(p, 0, 40, false, 0)
			tt.Advance(time.Second)
			if got := st.Y(); math.Abs(float64(got-tc.want)) > .1 {
				t.Fatalf("wheel: got %v want %v", got, tc.want)
			}
			before := st.Y()
			tt.Wheel(p, 0, 40, true, 0)
			if got := st.Y() - before; math.Abs(float64(got-40)) > .1 {
				t.Fatalf("precise: got %v want 40", got)
			}
			list.Focus()
			tt.Frame()
			before = st.Y()
			tt.Key(0, ui.KeyDown)
			if got := st.Y() - before; math.Abs(float64(got-40)) > .1 {
				t.Fatalf("key: got %v want 40", got)
			}
		})
	}
}

func TestListWheelScaleNestedHandler(t *testing.T) {
	st := ui.NewScrollState()
	items := make([]int, 100)
	for i := range items {
		items[i] = i
	}
	var received float32
	tt := ui.NewTester(func() {
		list := ui.List(items, func(i int) int { return i }, func(i int, _ ui.ListRow) {
			ui.Box().Style(style.Width(style.Fill), style.Height(40)).OnScroll(func(ev ui.ScrollEvent) bool {
				_, received = ev.Distance()
				return true
			})
		}).RowHeight(40).WheelScale(.5)
		list.Style(style.Width(style.Fill), style.Height(style.Fill)).TrackScroll(st)
	}, 300, 200)
	tt.Frame()
	tt.Wheel(ui.Point{X: 150, Y: 20}, 0, 40, false, 0)
	if received != 40 || st.Y() != 0 {
		t.Fatalf("nested handler received %v, list moved %v; want 40 and 0", received, st.Y())
	}
}

func TestMainChatDefaultWheelScale(t *testing.T) {
	a, tt := newHeadlessApp(false, "en")
	defer a.Close()
	th := a.activeThread()
	th.Messages = nil
	for i := 0; i < 30; i++ {
		th.Messages = append(th.Messages, &Message{ID: fmt.Sprint(i), IsUser: true, Text: fmt.Sprintf("Message %d", i)})
	}
	a.markChat()
	tt.Frame()
	tt.Frame()
	st := a.activeTab().chatScroll()
	if st.MaxY() < 200 || st.Y() < 100 {
		t.Fatalf("expected scrollable chat at bottom: y=%v max=%v", st.Y(), st.MaxY())
	}
	before := st.Y()
	tt.Wheel(ui.Point{X: 600, Y: 360}, 0, -40, false, 0)
	tt.Advance(time.Second)
	want := float32(-40 * a.EffectiveChatWheelScale())
	if got := st.Y() - before; math.Abs(float64(got-want)) > 2 {
		t.Fatalf("main chat wheel: got %v want %v", got, want)
	}
}

func TestMainChatWheelScaleFollowsPreference(t *testing.T) {
	a, tt := newHeadlessApp(false, "en")
	defer a.Close()
	a.PrefsPath = t.TempDir() + "/preferences.json"
	th := a.activeThread()
	th.Messages = nil
	for i := 0; i < 30; i++ {
		th.Messages = append(th.Messages, &Message{ID: fmt.Sprint(i), IsUser: true, Text: fmt.Sprintf("Message %d", i)})
	}
	a.SetChatWheelScale(0.5)
	a.markChat()
	tt.Frame()
	tt.Frame()
	st := a.activeTab().chatScroll()
	if st.MaxY() < 200 || st.Y() < 100 {
		t.Fatalf("expected scrollable chat at bottom: y=%v max=%v", st.Y(), st.MaxY())
	}
	before := st.Y()
	tt.Wheel(ui.Point{X: 600, Y: 360}, 0, -40, false, 0)
	tt.Advance(time.Second)
	if got := st.Y() - before; math.Abs(float64(got+20)) > 2 {
		t.Fatalf("main chat wheel at 0.5×: got %v want -20", got)
	}
}

func TestChatWheelScaleSettingsControl(t *testing.T) {
	app, tester := newHeadlessApp(false, "en")
	defer app.Close()
	app.PrefsPath = t.TempDir() + "/preferences.json"
	if got := app.EffectiveChatWheelScale(); got != 2 {
		t.Fatalf("default chat wheel scale = %v, want 2", got)
	}
	app.OpenSettings()
	app.SettingsSection = settingsSecAppearance
	app.SettingsSearch = ""
	app.markSettings()
	tester.Frame()
	if err := tester.Click("3×"); err != nil {
		t.Fatalf("select chat wheel scale: %v", err)
	}
	if app.ChatWheelScale != 3 {
		t.Fatalf("chat wheel scale = %v, want 3", app.ChatWheelScale)
	}
	app.ensureSignals()
	app.syncScalarSignalsScope(true)
	if got := app.sig.chatWheelSeg.Peek(); got != 4 {
		t.Fatalf("chat wheel segment = %d, want 4", got)
	}
}
