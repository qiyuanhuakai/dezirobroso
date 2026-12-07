//go:build windows && amd64

package main

import "testing"

func TestMixedDPIPosition(t *testing.T) {
	old, next := pt{324, 360}, pt{486, 540}
	down, at, pos := pt{1200, 570}, pt{1119, 480}, pt{-1400, -100}
	newPos, newAt := scalePosition(pos, at, down, old, next, true)
	if newPos.X-newAt.X != pos.X-at.X || newPos.Y-newAt.Y != pos.Y-at.Y ||
		down.X-newAt.X != 122 || down.Y-newAt.Y != 135 {
		t.Fatal("lost drag anchor", newPos, newAt)
	}
	feet, _ := scalePosition(pos, at, down, old, next, false)
	if feet.Y+next.Y != pos.Y+old.Y || feet.X+next.X/2 != pos.X+old.X/2 {
		t.Fatal("feet shifted", feet)
	}
	left := rect{-1920, -180, 0, 860}
	if fitWorkArea(pos, old, left) != pos {
		t.Fatal("negative origin lost")
	}
	if got := fitWorkArea(pt{-2300, 1000}, old, left); got != (pt{-1920, 500}) {
		t.Fatal(got)
	}
	if got := fitWorkArea(pos, old, rect{0, 0, 2560, 1400}); got != (pt{}) {
		t.Fatal("monitor disconnect", got)
	}
	if scaledHeight(360, 96, 144) != 540 || scaledHeight(360, 96, 192) != 720 ||
		scaledHeight(540, 144, 96) != 360 || scaledHeight(750, 96, 192) != 900 ||
		scaledHeight(750, 96, 96) != 750 {
		t.Fatal("DPI conversion or cap")
	}
}
