package remote

import (
	"fmt"
	"runtime"
)

// ErrInput is returned when this computer cannot apply remote keyboard or mouse.
var ErrInput = fmt.Errorf("This computer could not apply the remote keyboard and mouse.")

// Input is one pointer or key event from the controlling computer.
// X and Y are fractions of the shared screen, from 0 to 1.
type Input struct {
	Kind   string  `json:"kind"`
	X      float64 `json:"x,omitempty"`
	Y      float64 `json:"y,omitempty"`
	Button string  `json:"button,omitempty"`
	Dy     int     `json:"dy,omitempty"`
	Code   string  `json:"code,omitempty"`
	Down   bool    `json:"down,omitempty"`
}

// Injector applies pointer and key events on this computer.
type Injector interface {
	Move(x, y float64) error
	Button(button string, down bool) error
	Wheel(dy int) error
	Key(code string, down bool) error
}

func validInput(in Input) bool {
	switch in.Kind {
	case "move":
		return in.X >= 0 && in.X <= 1 && in.Y >= 0 && in.Y <= 1
	case "down", "up":
		return in.Button == "left" || in.Button == "right" || in.Button == "middle"
	case "wheel":
		return in.Dy != 0 && in.Dy > -40 && in.Dy < 40
	case "key":
		return in.Code != "" && len(in.Code) <= 32
	default:
		return false
	}
}

type keyCodes struct {
	win   uint16
	linux uint16
	mac   uint16
}

func domKey(code string) (keyCodes, bool) {
	if len(code) == 4 && code[:3] == "Key" {
		ch := code[3]
		if ch >= 'A' && ch <= 'Z' {
			return keyCodes{win: uint16(ch), linux: 30 + uint16(ch-'A'), mac: macLetter[ch-'A']}, true
		}
	}
	if len(code) == 6 && code[:5] == "Digit" {
		ch := code[5]
		if ch >= '0' && ch <= '9' {
			n := ch - '0'
			linux := uint16(11) // KEY_0
			if n > 0 {
				linux = uint16(n + 1) // KEY_1 is 2
			}
			return keyCodes{win: uint16(ch), linux: linux, mac: macDigit[n]}, true
		}
	}
	codes, ok := namedKeys[code]
	return codes, ok
}

var macLetter = [26]uint16{
	0, 11, 8, 2, 14, 3, 5, 4, 34, 38, 40, 37, 46, 45, 31, 35, 12, 15, 1, 17, 32, 9, 13, 7, 16, 6,
}

var macDigit = [10]uint16{29, 18, 19, 20, 21, 23, 22, 26, 28, 25}

var namedKeys = map[string]keyCodes{
	"Enter":          {win: 0x0D, linux: 28, mac: 36},
	"Backspace":      {win: 0x08, linux: 14, mac: 51},
	"Tab":            {win: 0x09, linux: 15, mac: 48},
	"Escape":         {win: 0x1B, linux: 1, mac: 53},
	"Space":          {win: 0x20, linux: 57, mac: 49},
	"ArrowLeft":      {win: 0x25, linux: 105, mac: 123},
	"ArrowUp":        {win: 0x26, linux: 103, mac: 126},
	"ArrowRight":     {win: 0x27, linux: 106, mac: 124},
	"ArrowDown":      {win: 0x28, linux: 108, mac: 125},
	"ShiftLeft":      {win: 0xA0, linux: 42, mac: 56},
	"ShiftRight":     {win: 0xA1, linux: 54, mac: 60},
	"ControlLeft":    {win: 0xA2, linux: 29, mac: 59},
	"ControlRight":   {win: 0xA3, linux: 97, mac: 62},
	"AltLeft":        {win: 0xA4, linux: 56, mac: 58},
	"AltRight":       {win: 0xA5, linux: 100, mac: 61},
	"MetaLeft":       {win: 0x5B, linux: 125, mac: 55},
	"MetaRight":      {win: 0x5C, linux: 126, mac: 54},
	"Delete":         {win: 0x2E, linux: 111, mac: 117},
	"Insert":         {win: 0x2D, linux: 110, mac: 114},
	"Home":           {win: 0x24, linux: 102, mac: 115},
	"End":            {win: 0x23, linux: 107, mac: 119},
	"PageUp":         {win: 0x21, linux: 104, mac: 116},
	"PageDown":       {win: 0x22, linux: 109, mac: 121},
	"CapsLock":       {win: 0x14, linux: 58, mac: 57},
	"NumLock":        {win: 0x90, linux: 69, mac: 71},
	"ScrollLock":     {win: 0x91, linux: 70, mac: 107},
	"Pause":          {win: 0x13, linux: 119, mac: 113},
	"PrintScreen":    {win: 0x2C, linux: 99, mac: 105},
	"ContextMenu":    {win: 0x5D, linux: 127, mac: 110},
	"Minus":          {win: 0xBD, linux: 12, mac: 27},
	"Equal":          {win: 0xBB, linux: 13, mac: 24},
	"BracketLeft":    {win: 0xDB, linux: 26, mac: 33},
	"BracketRight":   {win: 0xDD, linux: 27, mac: 30},
	"Backslash":      {win: 0xDC, linux: 43, mac: 42},
	"Semicolon":      {win: 0xBA, linux: 39, mac: 41},
	"Quote":          {win: 0xDE, linux: 40, mac: 39},
	"Comma":          {win: 0xBC, linux: 51, mac: 43},
	"Period":         {win: 0xBE, linux: 52, mac: 47},
	"Slash":          {win: 0xBF, linux: 53, mac: 44},
	"Backquote":      {win: 0xC0, linux: 41, mac: 50},
	"Numpad0":        {win: 0x60, linux: 82, mac: 82},
	"Numpad1":        {win: 0x61, linux: 79, mac: 83},
	"Numpad2":        {win: 0x62, linux: 80, mac: 84},
	"Numpad3":        {win: 0x63, linux: 81, mac: 85},
	"Numpad4":        {win: 0x64, linux: 75, mac: 86},
	"Numpad5":        {win: 0x65, linux: 76, mac: 87},
	"Numpad6":        {win: 0x66, linux: 77, mac: 88},
	"Numpad7":        {win: 0x67, linux: 71, mac: 89},
	"Numpad8":        {win: 0x68, linux: 72, mac: 91},
	"Numpad9":        {win: 0x69, linux: 73, mac: 92},
	"NumpadAdd":      {win: 0x6B, linux: 78, mac: 69},
	"NumpadSubtract": {win: 0x6D, linux: 74, mac: 78},
	"NumpadMultiply": {win: 0x6A, linux: 55, mac: 67},
	"NumpadDivide":   {win: 0x6F, linux: 98, mac: 75},
	"NumpadDecimal":  {win: 0x6E, linux: 83, mac: 65},
	"NumpadEnter":    {win: 0x0D, linux: 96, mac: 76},
	"F1":             {win: 0x70, linux: 59, mac: 122},
	"F2":             {win: 0x71, linux: 60, mac: 120},
	"F3":             {win: 0x72, linux: 61, mac: 99},
	"F4":             {win: 0x73, linux: 62, mac: 118},
	"F5":             {win: 0x74, linux: 63, mac: 96},
	"F6":             {win: 0x75, linux: 64, mac: 97},
	"F7":             {win: 0x76, linux: 65, mac: 98},
	"F8":             {win: 0x77, linux: 66, mac: 100},
	"F9":             {win: 0x78, linux: 67, mac: 101},
	"F10":            {win: 0x79, linux: 68, mac: 109},
	"F11":            {win: 0x7A, linux: 87, mac: 103},
	"F12":            {win: 0x7B, linux: 88, mac: 111},
}

func extendedKey(code string) bool {
	switch code {
	case "ControlRight", "AltRight", "MetaLeft", "MetaRight",
		"Insert", "Delete", "Home", "End", "PageUp", "PageDown",
		"ArrowLeft", "ArrowRight", "ArrowUp", "ArrowDown",
		"NumpadDivide", "NumpadEnter", "PrintScreen":
		return true
	default:
		return false
	}
}

func pasteModifier() string {
	if runtime.GOOS == "darwin" {
		return "MetaLeft"
	}
	return "ControlLeft"
}
