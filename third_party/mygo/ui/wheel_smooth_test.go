package ui

import (
	"math"
	"testing"
	"time"
)

func TestVirtualWheelGlideAndPreferences(t *testing.T) {
	for _, tc := range []struct {
		name    string
		precise bool
		prefs   Preferences
		smooth  bool
	}{
		{name: "wheel", smooth: true},
		{name: "touchpad", precise: true},
		{name: "reduce motion", prefs: Preferences{ReduceMotion: true}},
		{name: "disabled", prefs: Preferences{NoSmoothScrolling: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			items := make([]int, 100)
			for i := range items {
				items[i] = i
			}
			var list *ListElement[int, int]
			tester := NewTester(func() {
				list = List(items, func(i int) int { return i }, func(int, ListRow) {}).RowHeight(20)
			}, 200, 100)
			tester.SetPreferences(tc.prefs)
			box := tester.e.absRect(list.id)
			p := Point{box.X + box.W/2, box.Y + box.H/2}
			if took, _ := tester.e.scroll(p, 0, 60, tc.precise); !took {
				t.Fatal("wheel not consumed")
			}
			off, _, _ := list.v.bar()
			if tc.smooth {
				if off != 0 || len(tester.e.wheels) != 1 {
					t.Fatalf("glide not started: off=%v", off)
				}
				tester.Frame()
				off, _, _ = list.v.bar()
				if off <= 0 || off >= 60 {
					t.Fatalf("no intermediate frame: %v", off)
				}
				tester.Advance(200 * time.Millisecond)
				off, _, _ = list.v.bar()
				if math.Abs(off-60) > 1 {
					t.Fatalf("final offset %v", off)
				}
			} else if off != 60 || len(tester.e.wheels) != 0 {
				t.Fatalf("not immediate: off=%v wheels=%d", off, len(tester.e.wheels))
			}
		})
	}
}

func TestWheelShiftAndDisable(t *testing.T) {
	g := wheelGlide{toY: 100, lastY: 40}
	g.shifted(0, 55) // measurement changed the logical offset by 15
	if g.toY != 115 || g.lastY != 55 {
		t.Fatalf("shift: %+v", g)
	}
	items := make([]int, 100)
	for i := range items {
		items[i] = i
	}
	var list *ListElement[int, int]
	tester := NewTester(func() { list = List(items, func(i int) int { return i }, func(int, ListRow) {}).RowHeight(20) }, 200, 100)
	if !list.v.wheelStart(50) {
		t.Fatal("cannot scroll")
	}
	tester.e.wheelScroll(list.id, 0, 50)
	tester.e.wheelScroll(list.id, 0, 30)
	if got := tester.e.wheels[0].dy; got != 80 {
		t.Fatalf("notches not accumulated: %v", got)
	}
	tester.e.wheelScroll(list.id, 0, -20)
	if got := tester.e.wheels[0].dy; got != -20 {
		t.Fatalf("reverse did not cancel: %v", got)
	}
	tester.SetPreferences(Preferences{NoSmoothScrolling: true})
	if len(tester.e.wheels) != 0 {
		t.Fatal("wheel remained after disabling")
	}
	tester.SetPreferences(Preferences{})
	if len(tester.e.wheels) != 0 {
		t.Fatal("wheel resumed after enabling")
	}
}
