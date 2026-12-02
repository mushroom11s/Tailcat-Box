package hostbar

import "testing"

func TestDefaultCornerSitsAtTheBottomRight(t *testing.T) {
	x, y := defaultCorner(0, 0, 1920, 1040, 52, 52, 12)
	if x != 1856 || y != 976 {
		t.Fatalf("corner = %d,%d", x, y)
	}
}

func TestAnchorKeepsTheBottomRightWhenTheBarOpens(t *testing.T) {
	x, y := anchorBox(1856, 976, 1908, 1028, 180, 160, 0, 0, 1920, 1040)
	if x != 1728 || y != 868 {
		t.Fatalf("opened = %d,%d", x, y)
	}
	if x+180 > 1920 || y+160 > 1040 {
		t.Fatal("opened bar leaves the work area")
	}
}

func TestAnchorKeepsTheTopLeftAfterADrag(t *testing.T) {
	x, y := anchorBox(20, 16, 72, 68, 180, 160, 0, 0, 1920, 1040)
	if x != 20 || y != 16 {
		t.Fatalf("dragged = %d,%d", x, y)
	}
}
