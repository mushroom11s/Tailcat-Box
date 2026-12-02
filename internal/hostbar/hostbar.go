package hostbar

import "strings"

// Enabled is false in tests so a live host does not open a real window.
var Enabled = true

var (
	title  = "正在被控制"
	button = "结束控制"
)

// defaultCorner puts the bar in the bottom-right of the work area.
func defaultCorner(areaL, areaT, areaR, areaB, w, h, margin int) (x, y int) {
	x = areaR - w - margin
	y = areaB - h - margin
	if x < areaL {
		x = areaL
	}
	if y < areaT {
		y = areaT
	}
	return x, y
}

// anchorBox keeps the screen edge the bar is already against when it grows.
func anchorBox(curL, curT, curR, curB, newW, newH, areaL, areaT, areaR, areaB int) (x, y int) {
	if curR <= curL || curB <= curT || newW <= 0 || newH <= 0 {
		return defaultCorner(areaL, areaT, areaR, areaB, newW, newH, 0)
	}
	if areaR-curR <= curL-areaL {
		x = curR - newW
	} else {
		x = curL
	}
	if areaB-curB <= curT-areaT {
		y = curB - newH
	} else {
		y = curT
	}
	if x < areaL {
		x = areaL
	}
	if y < areaT {
		y = areaT
	}
	if maxX := areaR - newW; x > maxX && maxX >= areaL {
		x = maxX
	}
	if maxY := areaB - newH; y > maxY && maxY >= areaT {
		y = maxY
	}
	return x, y
}

// ApplyLocale picks the floating bar captions. An empty locale stays Chinese.
func ApplyLocale(locale string) {
	nextTitle, nextButton := "Being controlled", "Disconnect"
	if locale == "" || strings.HasPrefix(strings.ToLower(locale), "zh") {
		nextTitle, nextButton = "正在被控制", "断开控制"
	}
	setLabels(nextTitle, nextButton)
}
