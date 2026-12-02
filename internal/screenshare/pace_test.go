package screenshare

import (
	"testing"
	"time"
)

func TestPaceMatchesRemoteDesktop(t *testing.T) {
	if pace(5*time.Millisecond) != 11*time.Millisecond {
		t.Fatalf("fast grab should target 16ms, got %s", pace(5*time.Millisecond))
	}
	if pace(40*time.Millisecond) != time.Millisecond {
		t.Fatalf("slow grab should wait the minimum, got %s", pace(40*time.Millisecond))
	}
}
