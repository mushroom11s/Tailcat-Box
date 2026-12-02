//go:build windows

package remote

import "testing"

func TestCtrlHeldAcrossTheFollowingKey(t *testing.T) {
	noteMod(0xA2, false)
	noteMod(0xA2, true)
	ctrl, alt := chordDown()
	if !ctrl || alt {
		t.Fatalf("ctrl down ctrl=%v alt=%v", ctrl, alt)
	}
	noteMod(0x56, true) // V does not release Ctrl
	ctrl, _ = chordDown()
	if !ctrl {
		t.Fatal("V cleared Ctrl")
	}
	noteMod(0xA2, false)
	ctrl, _ = chordDown()
	if ctrl {
		t.Fatal("Ctrl stayed down")
	}
}
