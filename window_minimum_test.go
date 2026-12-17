package main

import "testing"

func TestMinimumWindowSize(t *testing.T) {
	for _, tc := range []struct{ width, height, wantW, wantH int }{
		{1889, 1080, 880, 510},
		{1920, 1040, 880, 491},
		{1366, 728, 647, 341},
		{1080, 1920, 600, 580},
		{3840, 2160, 880, 580},
		{1, 1, 600, 320},
		{0, 0, 880, 580},
	} {
		w, h := minimumWindowSize(tc.width, tc.height)
		if w != tc.wantW || h != tc.wantH {
			t.Errorf("minimumWindowSize(%d, %d) = %d, %d; want %d, %d", tc.width, tc.height, w, h, tc.wantW, tc.wantH)
		}
	}
}
