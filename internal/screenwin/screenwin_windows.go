//go:build windows

package screenwin

import (
	"context"
	"reflect"
	"sync"
	"time"
	"unsafe"

	"github.com/wailsapp/go-webview2/pkg/edge"
	"golang.org/x/sys/windows"
)

// Attach replaces WebView2's default popup (address bar, generic icon) with a
// plain window that uses this program's icon.
func Attach(ctx context.Context) {
	go func() {
		for i := 0; i < 50; i++ {
			if hookPopups(ctx) {
				return
			}
			time.Sleep(200 * time.Millisecond)
		}
	}()
}

const (
	slotEnvCreateController = 3
	slotControllerVisible   = 4
	slotControllerBounds    = 6
	slotControllerClose     = 24
	slotNewWindow           = 44
	slotTitleChanged        = 46
	slotGetTitle            = 48
	slotCloseRequested      = 59
	slotArgsPutWindow       = 4
	slotArgsPutHandled      = 6
	slotArgsGetDeferral     = 9
	slotArgsGetFeatures     = 10
	slotDeferralComplete    = 3
	slotFeatHasPosition     = 3
	slotFeatHasSize         = 4
	slotFeatLeft            = 5
	slotFeatTop             = 6
	slotFeatHeight          = 7
	slotFeatWidth           = 8
)

var (
	user32               = windows.NewLazySystemDLL("user32.dll")
	kernel32             = windows.NewLazySystemDLL("kernel32.dll")
	procRegisterClassEx  = user32.NewProc("RegisterClassExW")
	procCreateWindowEx   = user32.NewProc("CreateWindowExW")
	procDefWindowProc    = user32.NewProc("DefWindowProcW")
	procDestroyWindow    = user32.NewProc("DestroyWindow")
	procGetClientRect    = user32.NewProc("GetClientRect")
	procSetWindowText    = user32.NewProc("SetWindowTextW")
	procLoadImage        = user32.NewProc("LoadImageW")
	procLoadCursor       = user32.NewProc("LoadCursorW")
	procSendMessage      = user32.NewProc("SendMessageW")
	procGetModuleHandle  = kernel32.NewProc("GetModuleHandleW")
	procGetDpiForSystem  = user32.NewProc("GetDpiForSystem")
	procGetSystemMetrics = user32.NewProc("GetSystemMetrics")

	classOnce sync.Once
	className *uint16
	appIcon   uintptr
	popupProc = windows.NewCallback(onPopupMessage)
	popMu     sync.Mutex
	popups    = map[uintptr]*deskPopup{}
	hooked    bool
	envMu     sync.RWMutex
	envHolder *edge.ICoreWebView2Environment

	qiProc     = edge.NewComProc(func(_, _, _ uintptr) uintptr { return 0 })
	refProc    = edge.NewComProc(func(uintptr) uintptr { return 1 })
	newWinProc = edge.NewComProc(onNewWindow)
	madeProc   = edge.NewComProc(onController)
	titleProc  = edge.NewComProc(onTitle)
	closeProc  = edge.NewComProc(onWindowClose)
	newWinVtbl = &comVtbl{uintptr(qiProc), uintptr(refProc), uintptr(refProc), uintptr(newWinProc)}
	madeVtbl   = &comVtbl{uintptr(qiProc), uintptr(refProc), uintptr(refProc), uintptr(madeProc)}
	titleVtbl  = &comVtbl{uintptr(qiProc), uintptr(refProc), uintptr(refProc), uintptr(titleProc)}
	closeVtbl  = &comVtbl{uintptr(qiProc), uintptr(refProc), uintptr(refProc), uintptr(closeProc)}
	newWinHook = &comObject{vtbl: newWinVtbl}
)

type comVtbl struct {
	query, add, release, invoke uintptr
}

type comObject struct {
	vtbl *comVtbl
}

type madeObject struct {
	vtbl *comVtbl
	pop  *deskPopup
	args uintptr
	def  uintptr
}

type deskPopup struct {
	hwnd       uintptr
	controller *edge.ICoreWebView2Controller
	webview    *edge.ICoreWebView2
	made       *madeObject
	titleHook  *comObject
	closeHook  *comObject
	closed     bool
}

type wndClassExW struct {
	cbSize        uint32
	style         uint32
	lpfnWndProc   uintptr
	cbClsExtra    int32
	cbWndExtra    int32
	hInstance     windows.Handle
	hIcon         windows.Handle
	hCursor       windows.Handle
	hbrBackground windows.Handle
	lpszMenuName  *uint16
	lpszClassName *uint16
	hIconSm       windows.Handle
}

type winRect struct {
	left, top, right, bottom int32
}

func hookPopups(ctx context.Context) bool {
	if hooked {
		return true
	}
	view, env := webviewPtrs(ctx)
	if view == nil || env == nil {
		return false
	}
	envMu.Lock()
	envHolder = env
	envMu.Unlock()
	var token int64
	hr, _, _ := vslot(unsafe.Pointer(view), slotNewWindow).Call(
		uintptr(unsafe.Pointer(view)),
		uintptr(unsafe.Pointer(newWinHook)),
		uintptr(unsafe.Pointer(&token)),
	)
	if windows.Handle(hr) != windows.S_OK {
		return false
	}
	hooked = true
	return true
}

func webviewPtrs(ctx context.Context) (*edge.ICoreWebView2, *edge.ICoreWebView2Environment) {
	fe := ctx.Value("frontend")
	if fe == nil {
		return nil, nil
	}
	rv := reflect.ValueOf(fe)
	if rv.Kind() != reflect.Pointer || rv.IsNil() {
		return nil, nil
	}
	chromField, ok := rv.Type().Elem().FieldByName("chromium")
	if !ok {
		return nil, nil
	}
	chrom := readPtr(unsafe.Pointer(rv.Pointer()), chromField.Offset)
	if chrom == nil {
		return nil, nil
	}
	chromType := reflect.TypeOf(edge.Chromium{})
	webField, ok := chromType.FieldByName("webview")
	envField, okEnv := chromType.FieldByName("environment")
	if !ok || !okEnv {
		return nil, nil
	}
	return (*edge.ICoreWebView2)(readPtr(chrom, webField.Offset)),
		(*edge.ICoreWebView2Environment)(readPtr(chrom, envField.Offset))
}

func readPtr(base unsafe.Pointer, offset uintptr) unsafe.Pointer {
	if base == nil {
		return nil
	}
	return *(*unsafe.Pointer)(unsafe.Add(base, offset))
}

func vslot(obj unsafe.Pointer, index int) edge.ComProc {
	table := *(*unsafe.Pointer)(obj)
	return *(*edge.ComProc)(unsafe.Add(table, uintptr(index)*unsafe.Sizeof(uintptr(0))))
}

func onNewWindow(_, _, args uintptr) uintptr {
	openBlankPopup(args)
	return 0
}

func onController(this, hr, controller uintptr) uintptr {
	made := (*madeObject)(unsafe.Pointer(this))
	defer finishDeferral(made.def)
	if int32(hr) < 0 || controller == 0 || made.pop == nil || made.pop.closed {
		if made.pop != nil {
			made.pop.destroy()
		}
		return 0
	}
	ctrl := (*edge.ICoreWebView2Controller)(unsafe.Pointer(controller))
	ctrl.AddRef()
	made.pop.controller = ctrl
	vslot(unsafe.Pointer(ctrl), slotControllerVisible).Call(uintptr(unsafe.Pointer(ctrl)), 1)
	made.pop.fit()
	view, err := ctrl.GetCoreWebView2()
	if err != nil || view == nil {
		made.pop.destroy()
		return 0
	}
	view.AddRef()
	made.pop.webview = view
	made.pop.watchTitle()
	vslot(unsafe.Pointer(made.args), slotArgsPutWindow).Call(made.args, uintptr(unsafe.Pointer(view)))
	vslot(unsafe.Pointer(made.args), slotArgsPutHandled).Call(made.args, 1)
	return 0
}

func onTitle(_, sender, _ uintptr) uintptr {
	pop := popupByView((*edge.ICoreWebView2)(unsafe.Pointer(sender)))
	if pop == nil {
		return 0
	}
	var title *uint16
	hr, _, _ := vslot(unsafe.Pointer(sender), slotGetTitle).Call(sender, uintptr(unsafe.Pointer(&title)))
	if windows.Handle(hr) != windows.S_OK || title == nil {
		return 0
	}
	text := edge.UTF16PtrToString(title)
	edge.CoTaskMemFree(unsafe.Pointer(title))
	setWindowText(pop.hwnd, text)
	return 0
}

func onWindowClose(_, sender, _ uintptr) uintptr {
	if pop := popupByView((*edge.ICoreWebView2)(unsafe.Pointer(sender))); pop != nil {
		pop.destroy()
	}
	return 0
}

func openBlankPopup(args uintptr) {
	// Every window this app opens (screen share, remote, the allow prompt)
	// stays in a plain window. External links go through the system browser
	// and never reach this hook.
	var def uintptr
	hr, _, _ := vslot(unsafe.Pointer(args), slotArgsGetDeferral).Call(args, uintptr(unsafe.Pointer(&def)))
	if windows.Handle(hr) != windows.S_OK || def == 0 {
		return
	}
	ensureClass()
	width, height, left, top := popupBox(args)
	hwnd, _, _ := procCreateWindowEx.Call(
		0x00040000,
		uintptr(unsafe.Pointer(className)),
		0,
		0x00CF0000|0x02000000|0x10000000,
		uintptr(left),
		uintptr(top),
		uintptr(width),
		uintptr(height),
		0, 0, moduleHandle(), 0,
	)
	if hwnd == 0 {
		finishDeferral(def)
		return
	}
	if appIcon != 0 {
		procSendMessage.Call(hwnd, 0x0080, 1, appIcon)
		procSendMessage.Call(hwnd, 0x0080, 0, appIcon)
	}
	pop := &deskPopup{hwnd: hwnd}
	popMu.Lock()
	popups[hwnd] = pop
	popMu.Unlock()
	pop.made = &madeObject{vtbl: madeVtbl, pop: pop, args: args, def: def}
	env := currentEnv()
	if env == nil {
		pop.destroy()
		finishDeferral(def)
		return
	}
	hr, _, _ = vslot(unsafe.Pointer(env), slotEnvCreateController).Call(
		uintptr(unsafe.Pointer(env)),
		hwnd,
		uintptr(unsafe.Pointer(pop.made)),
	)
	if windows.Handle(hr) != windows.S_OK {
		pop.destroy()
		finishDeferral(def)
	}
}

func currentEnv() *edge.ICoreWebView2Environment {
	envMu.RLock()
	defer envMu.RUnlock()
	return envHolder
}

func finishDeferral(def uintptr) {
	if def == 0 {
		return
	}
	vslot(unsafe.Pointer(def), slotDeferralComplete).Call(def)
}

func popupBox(args uintptr) (int32, int32, int32, int32) {
	width, height := int32(1100), int32(720)
	var left, top int32
	hasPos := false
	var feat uintptr
	hr, _, _ := vslot(unsafe.Pointer(args), slotArgsGetFeatures).Call(args, uintptr(unsafe.Pointer(&feat)))
	if windows.Handle(hr) == windows.S_OK && feat != 0 {
		if has, ok := comBool(feat, slotFeatHasSize); ok && has {
			if w, ok := comU32(feat, slotFeatWidth); ok && w >= 320 {
				width = int32(w)
			}
			if h, ok := comU32(feat, slotFeatHeight); ok && h >= 240 {
				height = int32(h)
			}
		}
		if has, ok := comBool(feat, slotFeatHasPosition); ok && has {
			hasPos = true
			if x, ok := comU32(feat, slotFeatLeft); ok {
				left = int32(x)
			}
			if y, ok := comU32(feat, slotFeatTop); ok {
				top = int32(y)
			}
		}
	}
	width, height, left, top = scaleBox(width, height, left, top)
	if hasPos {
		return width, height, left, top
	}
	sw := systemMetric(0)
	sh := systemMetric(1)
	left = (sw - width) / 2
	top = (sh - height) / 2
	if left < 0 {
		left = 0
	}
	if top < 0 {
		top = 0
	}
	return width, height, left, top
}

func comBool(obj uintptr, slot int) (bool, bool) {
	var value int32
	hr, _, _ := vslot(unsafe.Pointer(obj), slot).Call(obj, uintptr(unsafe.Pointer(&value)))
	if windows.Handle(hr) != windows.S_OK {
		return false, false
	}
	return value != 0, true
}

func comU32(obj uintptr, slot int) (uint32, bool) {
	var value uint32
	hr, _, _ := vslot(unsafe.Pointer(obj), slot).Call(obj, uintptr(unsafe.Pointer(&value)))
	if windows.Handle(hr) != windows.S_OK {
		return 0, false
	}
	return value, true
}

func systemMetric(index uintptr) int32 {
	value, _, _ := procGetSystemMetrics.Call(index)
	return int32(value)
}

func scaleBox(width, height, left, top int32) (int32, int32, int32, int32) {
	dpi, _, _ := procGetDpiForSystem.Call()
	if dpi < 96 {
		return width, height, left, top
	}
	scale := int32(dpi)
	return width * scale / 96, height * scale / 96, left * scale / 96, top * scale / 96
}

func ensureClass() {
	classOnce.Do(func() {
		name, _ := windows.UTF16PtrFromString("TailcatPopup")
		className = name
		inst := moduleHandle()
		appIcon, _, _ = procLoadImage.Call(inst, 3, 1, 0, 0, 0x8040)
		cursor, _, _ := procLoadCursor.Call(0, 32512)
		wc := wndClassExW{
			cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
			style:         0x000B,
			lpfnWndProc:   popupProc,
			hInstance:     windows.Handle(inst),
			hIcon:         windows.Handle(appIcon),
			hCursor:       windows.Handle(cursor),
			hbrBackground: 6,
			lpszClassName: className,
			hIconSm:       windows.Handle(appIcon),
		}
		procRegisterClassEx.Call(uintptr(unsafe.Pointer(&wc)))
	})
}

func moduleHandle() uintptr {
	handle, _, _ := procGetModuleHandle.Call(0)
	return handle
}

func onPopupMessage(hwnd, msg, wp, lp uintptr) uintptr {
	switch msg {
	case 0x0005:
		if pop := popupByHWND(hwnd); pop != nil {
			pop.fit()
		}
		return 0
	case 0x0010:
		if pop := popupByHWND(hwnd); pop != nil {
			pop.destroy()
			return 0
		}
	}
	ret, _, _ := procDefWindowProc.Call(hwnd, msg, wp, lp)
	return ret
}

func (p *deskPopup) fit() {
	if p == nil || p.controller == nil {
		return
	}
	var box winRect
	procGetClientRect.Call(p.hwnd, uintptr(unsafe.Pointer(&box)))
	bounds := edge.RECT{Left: 0, Top: 0, Right: box.right, Bottom: box.bottom}
	vslot(unsafe.Pointer(p.controller), slotControllerBounds).Call(
		uintptr(unsafe.Pointer(p.controller)),
		uintptr(unsafe.Pointer(&bounds)),
	)
}

func (p *deskPopup) watchTitle() {
	if p == nil || p.webview == nil {
		return
	}
	p.titleHook = &comObject{vtbl: titleVtbl}
	p.closeHook = &comObject{vtbl: closeVtbl}
	var token int64
	vslot(unsafe.Pointer(p.webview), slotTitleChanged).Call(
		uintptr(unsafe.Pointer(p.webview)),
		uintptr(unsafe.Pointer(p.titleHook)),
		uintptr(unsafe.Pointer(&token)),
	)
	vslot(unsafe.Pointer(p.webview), slotCloseRequested).Call(
		uintptr(unsafe.Pointer(p.webview)),
		uintptr(unsafe.Pointer(p.closeHook)),
		uintptr(unsafe.Pointer(&token)),
	)
}

func (p *deskPopup) destroy() {
	if p == nil || p.closed {
		return
	}
	p.closed = true
	if p.controller != nil {
		vslot(unsafe.Pointer(p.controller), slotControllerClose).Call(uintptr(unsafe.Pointer(p.controller)))
	}
	popMu.Lock()
	delete(popups, p.hwnd)
	popMu.Unlock()
	if p.hwnd != 0 {
		procDestroyWindow.Call(p.hwnd)
	}
}

func popupByHWND(hwnd uintptr) *deskPopup {
	popMu.Lock()
	defer popMu.Unlock()
	return popups[hwnd]
}

func popupByView(view *edge.ICoreWebView2) *deskPopup {
	popMu.Lock()
	defer popMu.Unlock()
	for _, pop := range popups {
		if pop.webview == view {
			return pop
		}
	}
	return nil
}

func setWindowText(hwnd uintptr, text string) {
	if hwnd == 0 {
		return
	}
	ptr, err := windows.UTF16PtrFromString(text)
	if err != nil {
		return
	}
	procSetWindowText.Call(hwnd, uintptr(unsafe.Pointer(ptr)))
}
