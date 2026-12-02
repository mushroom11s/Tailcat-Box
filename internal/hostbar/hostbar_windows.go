//go:build windows

package hostbar

import (
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32              = windows.NewLazySystemDLL("user32.dll")
	gdi32               = windows.NewLazySystemDLL("gdi32.dll")
	procRegisterClass   = user32.NewProc("RegisterClassExW")
	procCreateWindowEx  = user32.NewProc("CreateWindowExW")
	procDefWindowProc   = user32.NewProc("DefWindowProcW")
	procGetMessage      = user32.NewProc("GetMessageW")
	procTranslate       = user32.NewProc("TranslateMessage")
	procDispatch        = user32.NewProc("DispatchMessageW")
	procPostMessage     = user32.NewProc("PostMessageW")
	procShowWindow      = user32.NewProc("ShowWindow")
	procSetWindowText   = user32.NewProc("SetWindowTextW")
	procSetWindowPos    = user32.NewProc("SetWindowPos")
	procGetSystemMetric = user32.NewProc("GetSystemMetrics")
	procSystemParams   = user32.NewProc("SystemParametersInfoW")
	procGetDpi          = user32.NewProc("GetDpiForSystem")
	procSetTimer        = user32.NewProc("SetTimer")
	procKillTimer       = user32.NewProc("KillTimer")
	procLoadCursor      = user32.NewProc("LoadCursorW")
	procLoadIcon        = user32.NewProc("LoadIconW")
	procExtractIconEx   = windows.NewLazySystemDLL("shell32.dll").NewProc("ExtractIconExW")
	procGetModule       = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetModuleHandleW")
	procCreateFont      = gdi32.NewProc("CreateFontW")
	procSendMessage     = user32.NewProc("SendMessageW")
	procFillRect        = user32.NewProc("FillRect")
	procGetClientRect   = user32.NewProc("GetClientRect")
	procCreateBrush     = gdi32.NewProc("CreateSolidBrush")
	procSetTextColor    = gdi32.NewProc("SetTextColor")
	procSetBkMode       = gdi32.NewProc("SetBkMode")
	procBeginPaint      = user32.NewProc("BeginPaint")
	procEndPaint        = user32.NewProc("EndPaint")
	procDrawText        = user32.NewProc("DrawTextW")
	procInvalidate      = user32.NewProc("InvalidateRect")
	procSetRgn          = user32.NewProc("SetWindowRgn")
	procRoundRgn        = gdi32.NewProc("CreateRoundRectRgn")
	procSetCapture      = user32.NewProc("SetCapture")
	procReleaseCapture  = user32.NewProc("ReleaseCapture")
	procGetCursor       = user32.NewProc("GetCursorPos")
	procGetWindowRect   = user32.NewProc("GetWindowRect")
	procGetDC           = user32.NewProc("GetDC")
	procReleaseDC       = user32.NewProc("ReleaseDC")
	procGetDpiWindow    = user32.NewProc("GetDpiForWindow")
	procSelectObject    = gdi32.NewProc("SelectObject")
	procDeleteObject    = gdi32.NewProc("DeleteObject")
	procGetStock        = gdi32.NewProc("GetStockObject")
	procTextExtent      = gdi32.NewProc("GetTextExtentPoint32W")
	procCreatePen       = gdi32.NewProc("CreatePen")
	procRoundRect       = gdi32.NewProc("RoundRect")
	procDrawIconEx      = user32.NewProc("DrawIconEx")
	procTrackMouse      = user32.NewProc("TrackMouseEvent")

	classOnce sync.Once
	className *uint16
	appIcon   uintptr
	fontPx    int32
	fontBold  uintptr
	brushBtn  uintptr
	ready     = make(chan struct{})
	readyOnce sync.Once
	gen       atomic.Int64
	barProc   = windows.NewCallback(onBar)

	ui struct {
		mu       sync.Mutex
		hwnd     uintptr
		brush    uintptr
		font     uintptr
		onEnd    func()
		shown    int64
		started  time.Time
		drag     bool
		open     bool
		tracking bool
		placed   bool
		press    bool
		dx       int32
		dy       int32
		btn      rect
	}
)

const (
	wsExTopmost    = 0x00000008
	wsExTool       = 0x00000080
	wsPopup        = 0x80000000
	wsVisible      = 0x10000000
	wsChild        = 0x40000000
	wsClipChildren = 0x02000000
	swShowNA       = 4
	swHide         = 0
	wmPaint        = 0x000F
	wmErase        = 0x0014
	wmTimer        = 0x0113
	wmLDown        = 0x0201
	wmLUp          = 0x0202
	wmMouseMove    = 0x0200
	wmMouseLeave   = 0x02A3
	wmSetFont      = 0x0030
	wmAppShow      = 0x8001
	wmAppHide      = 0x8002
	wmAppLabels    = 0x8003
	btnID          = 101
	ssIcon         = 0x0003
	ssNoPrefix     = 0x0080
	ssCenterImage  = 0x0200
	stmSetIcon     = 0x0170
	wmSetIcon      = 0x0080
)

type rect struct{ l, t, r, b int32 }

func setLabels(nextTitle, nextButton string) {
	ui.mu.Lock()
	title, button = nextTitle, nextButton
	hwnd := ui.hwnd
	ui.mu.Unlock()
	if hwnd != 0 {
		procPostMessage.Call(hwnd, wmAppLabels, 0, 0)
	}
}

// Show opens the always-on-top bar and returns a generation Hide must match.
func Show(onEnd func()) int {
	if !Enabled {
		return 0
	}
	n := int(gen.Add(1))
	ui.mu.Lock()
	ui.onEnd = onEnd
	ui.started = time.Now()
	ui.shown = int64(n)
	ui.mu.Unlock()
	startLoop()
	select {
	case <-ready:
	case <-time.After(2 * time.Second):
		return n
	}
	ui.mu.Lock()
	hwnd := ui.hwnd
	ui.mu.Unlock()
	if hwnd != 0 {
		procPostMessage.Call(hwnd, wmAppShow, 0, 0)
	}
	return n
}

// Hide closes the bar when gen is still the one on screen.
func Hide(n int) {
	if n == 0 || !Enabled {
		return
	}
	ui.mu.Lock()
	if ui.shown != int64(n) {
		ui.mu.Unlock()
		return
	}
	ui.shown = 0
	hwnd := ui.hwnd
	ui.mu.Unlock()
	if hwnd != 0 {
		procPostMessage.Call(hwnd, wmAppHide, 0, 0)
	}
}

func startLoop() {
	classOnce.Do(func() {
		go loop()
	})
}

func loop() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	register()
	hwnd := create()
	ui.mu.Lock()
	ui.hwnd = hwnd
	ui.mu.Unlock()
	readyOnce.Do(func() { close(ready) })
	if hwnd == 0 {
		return
	}
	var msg struct {
		hwnd    uintptr
		message uint32
		wParam  uintptr
		lParam  uintptr
		time    uint32
		x, y    int32
	}
	for {
		r, _, _ := procGetMessage.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(r) <= 0 {
			return
		}
		procTranslate.Call(uintptr(unsafe.Pointer(&msg)))
		procDispatch.Call(uintptr(unsafe.Pointer(&msg)))
	}
}

func register() {
	className, _ = windows.UTF16PtrFromString("TailcatHostBar")
	inst, _, _ := procGetModule.Call(0)
	cursor, _, _ := procLoadCursor.Call(0, 32512) // IDC_ARROW
	ui.brush, _, _ = procCreateBrush.Call(0x00FFFFFF)
	brushBtn, _, _ = procCreateBrush.Call(0x00F0F1FF)
	appIcon = loadAppIcon()
	cls := struct {
		size      uint32
		style     uint32
		wndProc   uintptr
		clsExtra  int32
		wndExtra  int32
		instance  uintptr
		icon      uintptr
		cursor    uintptr
		bg        uintptr
		menu      uintptr
		className uintptr
		iconSm    uintptr
	}{
		wndProc:   barProc,
		instance:  inst,
		icon:      appIcon,
		cursor:    cursor,
		bg:        ui.brush,
		className: uintptr(unsafe.Pointer(className)),
		iconSm:    appIcon,
	}
	cls.size = uint32(unsafe.Sizeof(cls))
	procRegisterClass.Call(uintptr(unsafe.Pointer(&cls)))
}

func create() uintptr {
	inst, _, _ := procGetModule.Call(0)
	hwnd, _, _ := procCreateWindowEx.Call(
		wsExTopmost|wsExTool,
		uintptr(unsafe.Pointer(className)),
		0,
		wsPopup|wsClipChildren,
		0, 0, 320, 36,
		0, 0, inst, 0,
	)
	if hwnd == 0 {
		return 0
	}
	if appIcon != 0 {
		procSendMessage.Call(hwnd, wmSetIcon, 1, appIcon)
		procSendMessage.Call(hwnd, wmSetIcon, 0, appIcon)
	}
	return hwnd
}

func loadAppIcon() uintptr {
	inst, _, _ := procGetModule.Call(0)
	icon, _, _ := procLoadIcon.Call(inst, 3)
	if icon != 0 {
		return icon
	}
	exe, err := os.Executable()
	if err != nil {
		return 0
	}
	ptr, err := windows.UTF16PtrFromString(exe)
	if err != nil {
		return 0
	}
	var large, small uintptr
	procExtractIconEx.Call(uintptr(unsafe.Pointer(ptr)), 0, uintptr(unsafe.Pointer(&large)), uintptr(unsafe.Pointer(&small)), 1)
	if large != 0 {
		return large
	}
	return small
}

func two(n int) string {
	if n < 10 {
		return "0" + itoa(n)
	}
	return itoa(n)
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [8]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

func place(hwnd uintptr) {
	dpi := windowDPI(hwnd)
	ui.mu.Lock()
	open := ui.open
	textTitle := title
	textButton := button
	placed := ui.placed
	ui.mu.Unlock()
	lay := measureBar(dpi, open, textTitle, textButton)
	var cur rect
	procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&cur)))
	areaL, areaT, areaR, areaB := workArea()
	var x, y int
	if !placed || cur.r <= cur.l {
		x, y = defaultCorner(areaL, areaT, areaR, areaB, int(lay.w), int(lay.h), int(px(dpi, 12)))
	} else {
		x, y = anchorBox(int(cur.l), int(cur.t), int(cur.r), int(cur.b), int(lay.w), int(lay.h), areaL, areaT, areaR, areaB)
	}
	ui.mu.Lock()
	ui.btn = lay.btn
	ui.placed = true
	ui.mu.Unlock()
	procSetWindowPos.Call(hwnd, ^uintptr(0), uintptr(x), uintptr(y), uintptr(lay.w), uintptr(lay.h), 0x0010)
	radius := int(lay.h / 2)
	if open {
		radius = int(px(dpi, 16))
	}
	round(hwnd, int(lay.w), int(lay.h), radius)
}

type barMetrics struct {
	w, h  int32
	btn   rect
	icon  rect
	title rect
	clock rect
}

func workArea() (l, t, r, b int) {
	var rc rect
	procSystemParams.Call(0x0030, 0, uintptr(unsafe.Pointer(&rc)), 0)
	if rc.r > rc.l && rc.b > rc.t {
		return int(rc.l), int(rc.t), int(rc.r), int(rc.b)
	}
	sw, _, _ := procGetSystemMetric.Call(0)
	sh, _, _ := procGetSystemMetric.Call(1)
	return 0, 0, int(sw), int(sh)
}

func windowDPI(hwnd uintptr) int {
	if hwnd != 0 && procGetDpiWindow.Find() == nil {
		dpi, _, _ := procGetDpiWindow.Call(hwnd)
		if dpi != 0 {
			return int(dpi)
		}
	}
	dpi, _, _ := procGetDpi.Call()
	if dpi == 0 {
		return 96
	}
	return int(dpi)
}

func px(dpi, n int) int32 {
	v := n * dpi / 96
	if v < 1 && n > 0 {
		return 1
	}
	return int32(v)
}

func ensureFonts(dpi int) {
	height := -px(dpi, 13)
	if height == fontPx && ui.font != 0 && fontBold != 0 {
		return
	}
	if ui.font != 0 {
		procDeleteObject.Call(ui.font)
	}
	if fontBold != 0 {
		procDeleteObject.Call(fontBold)
	}
	face, _ := windows.UTF16PtrFromString("Microsoft YaHei UI")
	ui.font, _, _ = procCreateFont.Call(uintptr(height), 0, 0, 0, 400, 0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(face)))
	fontBold, _, _ = procCreateFont.Call(uintptr(height), 0, 0, 0, 600, 0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(face)))
	fontPx = height
}

func textWidth(font uintptr, text string) int32 {
	if font == 0 || text == "" {
		return 0
	}
	hdc, _, _ := procGetDC.Call(0)
	if hdc == 0 {
		return 0
	}
	defer procReleaseDC.Call(0, hdc)
	prev, _, _ := procSelectObject.Call(hdc, font)
	units, err := windows.UTF16FromString(text)
	if err != nil || len(units) == 0 {
		return 0
	}
	n := len(units)
	if units[n-1] == 0 {
		n--
	}
	var sz struct{ cx, cy int32 }
	procTextExtent.Call(hdc, uintptr(unsafe.Pointer(&units[0])), uintptr(n), uintptr(unsafe.Pointer(&sz)))
	if prev != 0 {
		procSelectObject.Call(hdc, prev)
	}
	return sz.cx
}

func measureBar(dpi int, open bool, name, action string) barMetrics {
	ensureFonts(dpi)
	side := px(dpi, 52)
	icon := px(dpi, 28)
	if !open {
		at := (side - icon) / 2
		return barMetrics{
			w: side, h: side,
			icon: rect{l: at, t: at, r: at + icon, b: at + icon},
		}
	}
	pad := px(dpi, 12)
	line := px(dpi, 18)
	btnH := px(dpi, 28)
	inner := textWidth(ui.font, name)
	if clock := textWidth(ui.font, "00:00:00"); clock > inner {
		inner = clock
	}
	if actionW := textWidth(fontBold, action) + px(dpi, 16); actionW > inner {
		inner = actionW
	}
	if inner < icon {
		inner = icon
	}
	w := inner + pad*2
	iconAt := (w - icon) / 2
	titleT := pad + icon + px(dpi, 6)
	clockT := titleT + line
	btnT := clockT + line + px(dpi, 6)
	h := btnT + btnH + pad
	return barMetrics{
		w: w, h: h,
		icon:  rect{l: iconAt, t: pad, r: iconAt + icon, b: pad + icon},
		title: rect{l: pad, t: titleT, r: w - pad, b: titleT + line},
		clock: rect{l: pad, t: clockT, r: w - pad, b: clockT + line},
		btn:   rect{l: pad, t: btnT, r: w - pad, b: btnT + btnH},
	}
}

func round(hwnd uintptr, w, h, radius int) {
	if radius < 1 {
		radius = h / 2
	}
	rgn, _, _ := procRoundRgn.Call(0, 0, uintptr(w+1), uintptr(h+1), uintptr(radius*2), uintptr(radius*2))
	if rgn != 0 {
		procSetRgn.Call(hwnd, rgn, 1)
	}
}

func paintCaption() {
	ui.mu.Lock()
	hwnd := ui.hwnd
	ui.mu.Unlock()
	if hwnd != 0 {
		procInvalidate.Call(hwnd, 0, 1)
	}
}

func onBar(hwnd, msg, wParam, lParam uintptr) uintptr {
	switch msg {
	case wmErase:
		return 1
	case wmPaint:
		paintBar(hwnd)
		return 0
	case wmAppShow:
		ui.mu.Lock()
		ui.open = false
		ui.tracking = false
		ui.placed = false
		ui.mu.Unlock()
		place(hwnd)
		procSetTimer.Call(hwnd, 1, 1000, 0)
		procShowWindow.Call(hwnd, swShowNA)
		return 0
	case wmAppHide:
		procKillTimer.Call(hwnd, 1)
		procShowWindow.Call(hwnd, swHide)
		return 0
	case wmAppLabels:
		place(hwnd)
		paintCaption()
		return 0
	case wmTimer:
		paintCaption()
		return 0
	case wmLDown:
		if menuOpen() && hitEnd(hwnd, lParam) {
			ui.mu.Lock()
			ui.press = true
			ui.mu.Unlock()
			paintCaption()
			return 0
		}
		beginDrag(hwnd)
		return 0
	case wmMouseMove:
		trackLeave(hwnd)
		if !draggingNow() {
			setOpen(hwnd, true)
		}
		moveDrag(hwnd)
		return 0
	case wmMouseLeave:
		ui.mu.Lock()
		ui.tracking = false
		dragging := ui.drag
		ui.mu.Unlock()
		if !dragging {
			setOpen(hwnd, false)
		}
		return 0
	case wmLUp:
		ui.mu.Lock()
		press := ui.press
		moved := ui.drag
		fn := ui.onEnd
		ui.press = false
		ui.drag = false
		ui.mu.Unlock()
		procReleaseCapture.Call()
		if press && !moved && hitEnd(hwnd, lParam) && fn != nil {
			go fn()
		}
		return 0
	}
	r, _, _ := procDefWindowProc.Call(hwnd, msg, wParam, lParam)
	return r
}

func menuOpen() bool {
	ui.mu.Lock()
	defer ui.mu.Unlock()
	return ui.open
}

func draggingNow() bool {
	ui.mu.Lock()
	defer ui.mu.Unlock()
	return ui.drag
}

func setOpen(hwnd uintptr, next bool) {
	ui.mu.Lock()
	if ui.open == next {
		ui.mu.Unlock()
		return
	}
	ui.open = next
	ui.mu.Unlock()
	place(hwnd)
	paintCaption()
}

func trackLeave(hwnd uintptr) {
	ui.mu.Lock()
	if ui.tracking {
		ui.mu.Unlock()
		return
	}
	ui.tracking = true
	ui.mu.Unlock()
	tme := struct {
		cbSize    uint32
		flags     uint32
		hwndTrack uintptr
		hoverTime uint32
	}{flags: 2, hwndTrack: hwnd}
	tme.cbSize = uint32(unsafe.Sizeof(tme))
	procTrackMouse.Call(uintptr(unsafe.Pointer(&tme)))
}

func beginDrag(hwnd uintptr) {
	var cursor struct{ x, y int32 }
	var rect struct{ l, t, r, b int32 }
	procGetCursor.Call(uintptr(unsafe.Pointer(&cursor)))
	procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&rect)))
	ui.mu.Lock()
	ui.drag = true
	ui.dx = cursor.x - rect.l
	ui.dy = cursor.y - rect.t
	ui.mu.Unlock()
	procSetCapture.Call(hwnd)
}

func moveDrag(hwnd uintptr) {
	ui.mu.Lock()
	on := ui.drag
	dx, dy := ui.dx, ui.dy
	ui.mu.Unlock()
	if !on {
		return
	}
	var cursor struct{ x, y int32 }
	procGetCursor.Call(uintptr(unsafe.Pointer(&cursor)))
	var box struct{ l, t, r, b int32 }
	procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&box)))
	w, h := box.r-box.l, box.b-box.t
	procSetWindowPos.Call(hwnd, ^uintptr(0), uintptr(cursor.x-dx), uintptr(cursor.y-dy), uintptr(w), uintptr(h), 0x0010)
}

func hitEnd(_ uintptr, lParam uintptr) bool {
	x := int32(int16(lParam & 0xFFFF))
	y := int32(int16((lParam >> 16) & 0xFFFF))
	ui.mu.Lock()
	btn := ui.btn
	ui.mu.Unlock()
	const slop = 4
	return x >= btn.l-slop && x < btn.r+slop && y >= btn.t-slop && y < btn.b+slop
}

func paintBar(hwnd uintptr) {
	var ps [80]byte
	hdc, _, _ := procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
	if hdc == 0 {
		return
	}
	defer procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
	var box struct{ l, t, r, b int32 }
	procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&box)))
	procFillRect.Call(hdc, uintptr(unsafe.Pointer(&box)), ui.brush)
	procSetBkMode.Call(hdc, 1)
	ui.mu.Lock()
	open := ui.open
	started := ui.started
	textTitle := title
	textButton := button
	pressed := ui.press
	ui.mu.Unlock()
	dpi := windowDPI(hwnd)
	lay := measureBar(dpi, open, textTitle, textButton)
	ui.mu.Lock()
	ui.btn = lay.btn
	ui.mu.Unlock()
	pen, _, _ := procCreatePen.Call(0, 1, 0x00D5D8DE)
	if pen != 0 {
		oldPen, _, _ := procSelectObject.Call(hdc, pen)
		oldBrush, _, _ := procSelectObject.Call(hdc, ui.brush)
		radius := box.b
		if open {
			radius = px(dpi, 32)
		}
		procRoundRect.Call(hdc, 0, 0, uintptr(box.r-1), uintptr(box.b-1), uintptr(radius), uintptr(radius))
		procSelectObject.Call(hdc, oldBrush)
		procSelectObject.Call(hdc, oldPen)
		procDeleteObject.Call(pen)
	}
	if appIcon != 0 {
		procDrawIconEx.Call(hdc, uintptr(lay.icon.l), uintptr(lay.icon.t), appIcon, uintptr(lay.icon.r-lay.icon.l), uintptr(lay.icon.b-lay.icon.t), 0, 0, 3)
	}
	if !open {
		return
	}
	drawLabel(hdc, ui.font, 0x0029231F, lay.title, textTitle, true)
	drawLabel(hdc, ui.font, 0x0099918A, lay.clock, clockText(time.Since(started)), true)
	fill := brushBtn
	if pressed {
		fill, _, _ = procCreateBrush.Call(0x00E8E8FF)
	}
	nullPen, _, _ := procGetStock.Call(8)
	oldPen, _, _ := procSelectObject.Call(hdc, nullPen)
	oldBrush, _, _ := procSelectObject.Call(hdc, fill)
	radius := lay.btn.b - lay.btn.t
	procRoundRect.Call(hdc, uintptr(lay.btn.l), uintptr(lay.btn.t), uintptr(lay.btn.r), uintptr(lay.btn.b), uintptr(radius), uintptr(radius))
	procSelectObject.Call(hdc, oldBrush)
	procSelectObject.Call(hdc, oldPen)
	if pressed && fill != brushBtn {
		procDeleteObject.Call(fill)
	}
	drawLabel(hdc, fontBold, 0x00594DE3, lay.btn, textButton, true)
}

func drawLabel(hdc, font uintptr, color uint32, box rect, text string, center bool) {
	if font == 0 || text == "" {
		return
	}
	prev, _, _ := procSelectObject.Call(hdc, font)
	procSetTextColor.Call(hdc, uintptr(color))
	ptr, _ := windows.UTF16PtrFromString(text)
	flags := uintptr(0x824)
	if center {
		flags = 0x825
	}
	procDrawText.Call(hdc, uintptr(unsafe.Pointer(ptr)), ^uintptr(0), uintptr(unsafe.Pointer(&box)), flags)
	if prev != 0 {
		procSelectObject.Call(hdc, prev)
	}
}

func clockText(elapsed time.Duration) string {
	if elapsed < 0 {
		elapsed = 0
	}
	total := int(elapsed / time.Second)
	return two(total/3600) + ":" + two((total%3600)/60) + ":" + two(total%60)
}
