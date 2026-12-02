package hostbar

import "strings"

// Enabled is false in tests so a live host does not open a real window.
var Enabled = true

var (
	title  = "正在被控制"
	button = "结束控制"
)

// ApplyLocale picks the floating bar captions. An empty locale stays Chinese.
func ApplyLocale(locale string) {
	nextTitle, nextButton := "Being controlled", "Disconnect"
	if locale == "" || strings.HasPrefix(strings.ToLower(locale), "zh") {
		nextTitle, nextButton = "正在被控制", "断开控制"
	}
	setLabels(nextTitle, nextButton)
}
