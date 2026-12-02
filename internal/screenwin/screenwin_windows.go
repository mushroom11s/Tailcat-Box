//go:build windows

package screenwin

import (
	"context"
	"os"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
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
			if hooked.Load() || scheduleHook(ctx) {
				return
			}
			time.Sleep(200 * time.Millisecond)
		}
	}()
}

// scheduleHook asks the window thread to register the popup handler. WebView2
// delivers the event on the thread that registered it, and that thread has to
// be the one already pumping messages.
func scheduleHook(ctx context.Context) bool {
	if ctx == nil || hooked.Load() {
		return hooked.Load()
	}
	view, env := webviewPtrs(ctx)
	if view == nil || env == nil {
		return false
	}
	hwnd := chromiumHWND(ctx)
	tid, _, _ := procThreadOfWindow.Call(hwnd, 0)
	cur, _, _ := procCurrentThread.Call()
	if hwnd == 0 || tid == 0 || tid == cur {
		return hookPopups(ctx)
	}
	if !atomic.CompareAndSwapInt32(&hookArmed, 0, 1) {
		return false
	}
	pendingCtx.Store(ctx)
	hook, _, _ := procSetHook.Call(whGetMessage, getMsgProc, 0, tid)
	if hook == 0 {
		atomic.StoreInt32(&hookArmed, 0)
		return false
	}
	msgHook.Store(hook)
	if posted, _, _ := procPostThread.Call(tid, 0, 0, 0); posted == 0 {
		procUnhook.Call(hook)
		msgHook.Store(0)
		atomic.StoreInt32(&hookArmed, 0)
		return false
	}
	return false
}

func onUIMessage(code, wp, lp uintptr) uintptr {
	hook := msgHook.Load()
	if int32(code) >= 0 && atomic.CompareAndSwapInt32(&hookRan, 0, 1) {
		ctx, _ := pendingCtx.Load().(context.Context)
		ok := ctx != nil && hookPopups(ctx)
		if hook != 0 {
			procUnhook.Call(hook)
			msgHook.Store(0)
		}
		if !ok {
			atomic.StoreInt32(&hookRan, 0)
			atomic.StoreInt32(&hookArmed, 0)
		}
	}
	next, _, _ := procCallNext.Call(hook, code, wp, lp)
	return next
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
	slotArgsGetURI          = 3
	slotArgsPutWindow       = 4
	slotArgsPutHandled      = 6
	slotArgsGetDeferral     = 9
	whGetMessage            = 3
	eNoInterface            = 0x80004002
	ePointer                = 0x80004003
	windowTitle             = "Tailcat Box"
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
	procLoadIcon         = user32.NewProc("LoadIconW")
	procLoadCursor       = user32.NewProc("LoadCursorW")
	procSendMessage      = user32.NewProc("SendMessageW")
	procGetModuleHandle  = kernel32.NewProc("GetModuleHandleW")
	procGetDpiForSystem  = user32.NewProc("GetDpiForSystem")
	procGetSystemMetrics = user32.NewProc("GetSystemMetrics")
	procThreadOfWindow   = user32.NewProc("GetWindowThreadProcessId")
	procCurrentThread    = kernel32.NewProc("GetCurrentThreadId")
	procSetHook          = user32.NewProc("SetWindowsHookExW")
	procUnhook           = user32.NewProc("UnhookWindowsHookEx")
	procCallNext         = user32.NewProc("CallNextHookEx")
	procPostThread       = user32.NewProc("PostThreadMessageW")
	procExtractIconEx    = windows.NewLazySystemDLL("shell32.dll").NewProc("ExtractIconExW")

	classOnce sync.Once
	className *uint16
	appIcon   uintptr
	appIconSm uintptr
	popupProc = windows.NewCallback(onPopupMessage)
	popMu     sync.Mutex
	popups    = map[uintptr]*deskPopup{}
	hooked    atomic.Bool
	envMu     sync.RWMutex
	envHolder *edge.ICoreWebView2Environment

	hookArmed  int32
	hookRan    int32
	msgHook    atomic.Uintptr
	pendingCtx atomic.Value
	getMsgProc = windows.NewCallback(onUIMessage)

	refProc    = edge.NewComProc(func(uintptr) uintptr { return 1 })
	newWinProc = edge.NewComProc(onNewWindow)
	madeProc   = edge.NewComProc(onController)
	titleProc  = edge.NewComProc(onTitle)
	closeProc  = edge.NewComProc(onWindowClose)
	newWinVtbl = &comVtbl{acceptQI(&iidNewWindow), uintptr(refProc), uintptr(refProc), uintptr(newWinProc)}
	madeVtbl   = &comVtbl{acceptQI(&iidControllerDone), uintptr(refProc), uintptr(refProc), uintptr(madeProc)}
	titleVtbl  = &comVtbl{acceptQI(&iidTitleChanged), uintptr(refProc), uintptr(refProc), uintptr(titleProc)}
	closeVtbl  = &comVtbl{acceptQI(&iidWindowClose), uintptr(refProc), uintptr(refProc), uintptr(closeProc)}
	newWinHook = &comObject{vtbl: newWinVtbl}

	iidUnknown = windows.GUID{
		Data1: 0x00000000, Data2: 0x0000, Data3: 0x0000,
		Data4: [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46},
	}
	iidNewWindow = windows.GUID{
		Data1: 0xD4C185FE, Data2: 0xC81C, Data3: 0x4989,
		Data4: [8]byte{0x97, 0xAF, 0x2D, 0x3F, 0xA7, 0xAB, 0x56, 0x51},
	}
	iidControllerDone = windows.GUID{
		Data1: 0x6C4819F3, Data2: 0xC9B7, Data3: 0x4260,
		Data4: [8]byte{0x81, 0x27, 0xC9, 0xF5, 0xBD, 0xE7, 0xF6, 0x8C},
	}
	iidTitleChanged = windows.GUID{
		Data1: 0xF5F2B923, Data2: 0x953E, Data3: 0x4042,
		Data4: [8]byte{0x9F, 0x95, 0xF3, 0xA1, 0x18, 0xE1, 0xAF, 0xD4},
	}
	iidWindowClose = windows.GUID{
		Data1: 0x5C19E9E0, Data2: 0x092F, Data3: 0x486B,
		Data4: [8]byte{0xAF, 0xFA, 0xCA, 0x82, 0x31, 0x91, 0x30, 0x39},
	}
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
	if hooked.Load() {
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
	hooked.Store(true)
	return true
}

func acceptQI(iid *windows.GUID) uintptr {
	return uintptr(edge.NewComProc(func(this, riid, out uintptr) uintptr {
		return queryKnown(this, riid, out, iid)
	}))
}

func queryKnown(this, riid, out uintptr, want *windows.GUID) uintptr {
	if out == 0 {
		return ePointer
	}
	*(*uintptr)(unsafe.Pointer(out)) = 0
	if this == 0 || riid == 0 || want == nil {
		return eNoInterface
	}
	got := *(*windows.GUID)(unsafe.Pointer(riid))
	if got != iidUnknown && got != *want {
		return eNoInterface
	}
	*(*uintptr)(unsafe.Pointer(out)) = this
	return 0
}

func webviewPtrs(ctx context.Context) (*edge.ICoreWebView2, *edge.ICoreWebView2Environment) {
	chrom := chromiumPtr(ctx)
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

func chromiumPtr(ctx context.Context) unsafe.Pointer {
	if ctx == nil {
		return nil
	}
	fe := ctx.Value("frontend")
	if fe == nil {
		return nil
	}
	rv := reflect.ValueOf(fe)
	if rv.Kind() != reflect.Pointer || rv.IsNil() {
		return nil
	}
	chromField, ok := rv.Type().Elem().FieldByName("chromium")
	if !ok {
		return nil
	}
	return readPtr(unsafe.Pointer(rv.Pointer()), chromField.Offset)
}

func chromiumHWND(ctx context.Context) uintptr {
	chrom := chromiumPtr(ctx)
	if chrom == nil {
		return 0
	}
	field, ok := reflect.TypeOf(edge.Chromium{}).FieldByName("hwnd")
	if !ok {
		return 0
	}
	return *(*uintptr)(unsafe.Add(chrom, field.Offset))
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
	if !ownPopup(comString(args, slotArgsGetURI)) {
		return 0
	}
	openBlankPopup(args)
	return 0
}

func ownPopup(uri string) bool {
	uri = strings.TrimSpace(strings.ToLower(uri))
	return uri == "" || strings.HasPrefix(uri, "about:")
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
	if text == "" || strings.EqualFold(text, "about:blank") {
		text = windowTitle
	}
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
	title, _ := windows.UTF16PtrFromString(windowTitle)
	hwnd, _, _ := procCreateWindowEx.Call(
		0x00040000,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(title)),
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
	}
	small := appIconSm
	if small == 0 {
		small = appIcon
	}
	if small != 0 {
		procSendMessage.Call(hwnd, 0x0080, 0, small)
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
		appIcon, appIconSm = loadAppIcons()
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
			hIconSm:       windows.Handle(appIconSm),
		}
		procRegisterClassEx.Call(uintptr(unsafe.Pointer(&wc)))
	})
}

func moduleHandle() uintptr {
	handle, _, _ := procGetModuleHandle.Call(0)
	return handle
}

func loadAppIcons() (uintptr, uintptr) {
	large, _, _ := procLoadIcon.Call(moduleHandle(), 3)
	var small uintptr
	if large == 0 {
		exe, err := os.Executable()
		if err != nil {
			return 0, 0
		}
		ptr, err := windows.UTF16PtrFromString(exe)
		if err != nil {
			return 0, 0
		}
		procExtractIconEx.Call(uintptr(unsafe.Pointer(ptr)), 0, uintptr(unsafe.Pointer(&large)), uintptr(unsafe.Pointer(&small)), 1)
	}
	if small == 0 {
		small = large
	}
	if large == 0 {
		large = small
	}
	return large, small
}

func comString(obj uintptr, slot int) string {
	if obj == 0 {
		return ""
	}
	var ptr *uint16
	hr, _, _ := vslot(unsafe.Pointer(obj), slot).Call(obj, uintptr(unsafe.Pointer(&ptr)))
	if windows.Handle(hr) != windows.S_OK || ptr == nil {
		return ""
	}
	text := edge.UTF16PtrToString(ptr)
	edge.CoTaskMemFree(unsafe.Pointer(ptr))
	return text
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

// CloseAll closes every window this app opened for remote control or screen share.
func CloseAll() {
	popMu.Lock()
	list := make([]*deskPopup, 0, len(popups))
	for _, pop := range popups {
		list = append(list, pop)
	}
	popMu.Unlock()
	for _, pop := range list {
		pop.destroy()
	}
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
