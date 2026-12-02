//go:build windows

package remote

import (
	"runtime"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	whKeyboardLL  = 13
	wmKeyDown     = 0x0100
	wmKeyUp       = 0x0101
	wmSysKeyDown  = 0x0104
	wmSysKeyUp    = 0x0105
	llkhfExtended = 0x01
	llkhfInjected = 0x10
)

type keyEv struct {
	code string
	down bool
	ctrl bool
	alt  bool
}

type kbdLL struct {
	vk    uint32
	scan  uint32
	flags uint32
	time  uint32
	extra uintptr
}

var (
	keyOnce        sync.Once
	keyMu          sync.Mutex
	keyOn          bool
	keySend        keyHandler
	keyQueue       = make(chan keyEv, 256)
	modMu          sync.Mutex
	modCtrl        bool
	modAlt         bool
	keyUser        = windows.NewLazySystemDLL("user32.dll")
	procSetHook    = keyUser.NewProc("SetWindowsHookExW")
	procNext       = keyUser.NewProc("CallNextHookEx")
	procAsync      = keyUser.NewProc("GetAsyncKeyState")
	procForeground = keyUser.NewProc("GetForegroundWindow")
	procThreadPid  = keyUser.NewProc("GetWindowThreadProcessId")
	procGetMsg     = keyUser.NewProc("GetMessageW")
	vkCodes        map[uint16]string
)

func init() {
	vkCodes = make(map[uint16]string, len(namedKeys))
	for code, keys := range namedKeys {
		if code == "NumpadEnter" || keys.win == 0 {
			continue
		}
		if _, exists := vkCodes[keys.win]; exists {
			continue
		}
		vkCodes[keys.win] = code
	}
}

// ArmKeys sends shortcut keys to the controlled computer while the remote
// picture is focused, including chords the window would otherwise keep.
func ArmKeys(send keyHandler) {
	keyMu.Lock()
	keySend = send
	keyOn = send != nil
	keyMu.Unlock()
	keyOnce.Do(func() {
		go consumeKeys()
		go keyLoop()
	})
}

func DisarmKeys() {
	keyMu.Lock()
	keyOn = false
	keyMu.Unlock()
}

func consumeKeys() {
	for ev := range keyQueue {
		keyMu.Lock()
		send := keySend
		keyMu.Unlock()
		if send == nil {
			continue
		}
		_ = send(ev.code, ev.down, ev.ctrl, ev.alt)
	}
}

func keyLoop() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	hook, _, _ := procSetHook.Call(whKeyboardLL, windows.NewCallback(keyProc), 0, 0)
	if hook == 0 {
		return
	}
	var msg struct {
		hwnd    uintptr
		message uint32
		wparam  uintptr
		lparam  uintptr
		time    uint32
		x, y    int32
	}
	for {
		r, _, _ := procGetMsg.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if r == 0 || int32(r) < 0 {
			return
		}
	}
}

func keyProc(nCode, wParam, lParam uintptr) uintptr {
	if int32(nCode) >= 0 {
		info := (*kbdLL)(unsafe.Pointer(lParam))
		if info.flags&llkhfInjected == 0 {
			down := wParam == wmKeyDown || wParam == wmSysKeyDown
			noteMod(uint16(info.vk), down)
			if keysArmed() && foregroundIsOurs() {
				if code, ok := codeFromVK(uint16(info.vk), info.flags); ok {
					ctrl, alt := chordDown()
					ev := keyEv{code: code, down: down, ctrl: ctrl, alt: alt}
					select {
					case keyQueue <- ev:
						return 1
					default:
					}
				}
			}
		}
	}
	next, _, _ := procNext.Call(0, uintptr(nCode), wParam, lParam)
	return next
}

func noteMod(vk uint16, down bool) {
	switch vk {
	case 0x11, 0xA2, 0xA3: // Ctrl, Left Ctrl, Right Ctrl
		modMu.Lock()
		modCtrl = down
		modMu.Unlock()
	case 0x12, 0xA4, 0xA5: // Alt, Left Alt, Right Alt
		modMu.Lock()
		modAlt = down
		modMu.Unlock()
	}
}

func chordDown() (ctrl, alt bool) {
	modMu.Lock()
	ctrl, alt = modCtrl, modAlt
	modMu.Unlock()
	if asyncDown(0x11) || asyncDown(0xA2) || asyncDown(0xA3) {
		ctrl = true
	}
	if asyncDown(0x12) || asyncDown(0xA4) || asyncDown(0xA5) {
		alt = true
	}
	return ctrl, alt
}

func keysArmed() bool {
	keyMu.Lock()
	on := keyOn
	keyMu.Unlock()
	return on
}

func foregroundIsOurs() bool {
	hwnd, _, _ := procForeground.Call()
	if hwnd == 0 {
		return false
	}
	var pid uint32
	procThreadPid.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	return pid == windows.GetCurrentProcessId()
}

func asyncDown(vk uintptr) bool {
	r, _, _ := procAsync.Call(vk)
	return r&0x8000 != 0
}

func codeFromVK(vk uint16, flags uint32) (string, bool) {
	if vk >= 'A' && vk <= 'Z' {
		return "Key" + string(rune(vk)), true
	}
	if vk >= '0' && vk <= '9' {
		return "Digit" + string(rune(vk)), true
	}
	if vk == 0x0D && flags&llkhfExtended != 0 {
		return "NumpadEnter", true
	}
	code, ok := vkCodes[vk]
	return code, ok
}
