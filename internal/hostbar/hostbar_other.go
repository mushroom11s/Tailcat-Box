//go:build !windows

package hostbar

func setLabels(nextTitle, nextButton string) {
	title, button = nextTitle, nextButton
}

// Show would open the controlled-side bar. Other systems have no overlay yet.
func Show(func()) int { return 0 }

// Hide removes the bar opened with the same generation.
func Hide(int) {}
