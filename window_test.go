//go:build windows

package main

import "testing"

func TestWindowFitsTheScreen(t *testing.T) {
	for _, c := range []struct{ want, screen, lo, hi, get int }{
		{1245, 1080, 0, 1008, 936},  // laptop at 150%, taskbar below
		{1245, 1080, 72, 1080, 936}, // taskbar above
		{830, 1080, 0, 1032, 830},   // fits already
		{1245, 1440, 0, 1368, 1245},
		{830, 1080, 0, 0, 830}, // Windows gave no answer
	} {
		got := int(fit(c.want, c.screen, c.lo, c.hi))
		top := (c.screen - got) / 2
		if got != c.get || c.hi > 0 && (top < c.lo || top+got > c.hi) {
			t.Errorf("%+v: height %d, top %d", c, got, top)
		}
	}
}
