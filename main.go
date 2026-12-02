package main

import (
	"embed"
	"os"
	goruntime "runtime"
	"strings"

	"github.com/mushroom11s/tailcat-box/internal/linuxwebview"
	"github.com/mushroom11s/tailcat-box/internal/sas"
	"github.com/mushroom11s/tailcat-box/internal/screenwin"
	"github.com/mushroom11s/tailcat-box/internal/sshterm"
	"github.com/mushroom11s/tailcat-box/internal/tray"
	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/menu"
	"github.com/wailsapp/wails/v2/pkg/menu/keys"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/linux"
	"github.com/wailsapp/wails/v2/pkg/options/mac"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

//go:embed all:frontend/dist
var assets embed.FS

// appIcon is the Linux window icon. macOS and Windows take theirs from the bundle.
//
//go:embed build/appicon.png
var appIcon []byte

func main() {
	if sas.HandleArgs(os.Args[1:]) {
		return
	}
	if sshterm.HandleArgs(os.Args[1:]) {
		return
	}
	// The full Linux package ships WebKitGTK with WebRTC beside the binary.
	linuxwebview.UseBundledWebKit()
	// Create an instance of the app structure
	app := NewApp()

	// Create application with options.
	// 1152x720 is 16:10 and smaller in area than the old 1100x980, so the
	// window reads as a wide rectangle and still fits a 1366x768 laptop
	// above the taskbar. Taller pages such as Mew Share scroll. Windows
	// includes the title bar in this height; macOS and Linux use it as
	// the content height.
	// Lets window.open (shared-screen window) create a real window on macOS.
	// Must run before wails.Run sets the WKWebView UI delegate.
	screenwin.Install()
	err := wails.Run(&options.App{
		Title:     windowTitle,
		Width:     1152,
		Height:    720,
		MinWidth:  1024,
		MinHeight: 680,
		// macOS hides on the red button itself. Windows routes the close through
		// OnBeforeClose so the remote window can close before the app hides.
		HideWindowOnClose: tray.Available() && goruntime.GOOS != "windows",
		OnBeforeClose:     app.beforeClose,
		// macOS draws this in the system menu bar. Windows and Linux would
		// draw it as a second bar under the native title, so it stays unset.
		Menu: app.startupApplicationMenu(),
		// Mac is ignored on Windows and Linux. Leave Fullscreen unset so the
		// window opens windowed; the green button and View menu enter fullscreen.
		Mac: macWindowChrome(),
		// The caption uses the same colours as the page background, and
		// Windows 11 keeps the rounded window corners.
		Windows: &windows.Options{
			Theme: windows.SystemDefault,
			CustomTheme: &windows.ThemeSettings{
				LightModeTitleBar:          windows.RGB(231, 238, 252),
				LightModeTitleBarInactive:  windows.RGB(231, 238, 252),
				LightModeTitleText:         windows.RGB(28, 24, 48),
				LightModeTitleTextInactive: windows.RGB(28, 24, 48),
				LightModeBorder:            windows.RGB(210, 216, 236),
				LightModeBorderInactive:    windows.RGB(210, 216, 236),
				DarkModeTitleBar:           windows.RGB(20, 18, 44),
				DarkModeTitleBarInactive:   windows.RGB(20, 18, 44),
				DarkModeTitleText:          windows.RGB(244, 242, 251),
				DarkModeTitleTextInactive:  windows.RGB(244, 242, 251),
				DarkModeBorder:             windows.RGB(44, 40, 72),
				DarkModeBorderInactive:     windows.RGB(44, 40, 72),
			},
		},
		Linux: &linux.Options{
			Icon:        appIcon,
			ProgramName: "tailcat-box",
			// Same as Wails' default when Linux is nil (wails#2977).
			WebviewGpuPolicy: linux.WebviewGpuPolicyNever,
		},
		AssetServer: &assetserver.Options{
			Assets: assets,
		},
		BackgroundColour: &options.RGBA{R: 231, G: 238, B: 252, A: 255},
		DragAndDrop: &options.DragAndDrop{
			EnableFileDrop:     true,
			DisableWebViewDrop: true,
		},
		OnStartup:  app.startup,
		OnShutdown: app.shutdown,
		Bind: []interface{}{
			app,
		},
	})

	if err != nil {
		println("Error:", err.Error())
	}
}

// usesSystemMenuBar reports whether the OS shows the application menu outside
// the window. Windows and Linux paint it as an in-window menu strip.
func usesSystemMenuBar() bool {
	return goruntime.GOOS == "darwin"
}

func (a *App) startupApplicationMenu() *menu.Menu {
	if a == nil || !usesSystemMenuBar() {
		return nil
	}
	return a.applicationMenu(productTitle("en"))
}

func (a *App) syncApplicationMenu(title string) {
	if a == nil || a.ctx == nil || !usesSystemMenuBar() {
		return
	}
	runtime.MenuSetApplicationMenu(a.ctx, a.applicationMenu(title))
}

func (a *App) applicationMenu(title string) *menu.Menu {
	labels := tray.LabelsForLocale("")
	if a != nil {
		labels = tray.LabelsForLocale(a.uiLocale)
	}
	locale := ""
	if a != nil {
		locale = a.menuLocale()
	}
	m := menu.NewMenu()
	appMenu := m.AddSubmenu(title)
	appMenu.AddText(labels.Open, nil, func(_ *menu.CallbackData) {
		a.showWindow()
	})
	// Cmd+H must hide the application (NSApp hide), not only orderOut the window.
	appMenu.AddText(labels.Hide, keys.CmdOrCtrl("h"), func(_ *menu.CallbackData) {
		a.hideApp()
	})
	appMenu.AddText(closeWindowLabel(locale), keys.CmdOrCtrl("w"), func(_ *menu.CallbackData) {
		// Same idea as the red traffic light with HideWindowOnClose: leave the
		// menu-bar tray running. WindowHide keeps the process alive.
		a.hideWindow()
	})
	appMenu.AddSeparator()
	appMenu.AddText(labels.Chat, nil, func(_ *menu.CallbackData) {
		a.navigate(tray.PageChat)
	})
	appMenu.AddText(labels.Tunnel, nil, func(_ *menu.CallbackData) {
		a.navigate(tray.PageTunnel)
	})
	appMenu.AddText(labels.Settings, nil, func(_ *menu.CallbackData) {
		a.navigate(tray.PageSettings)
	})
	appMenu.AddSeparator()
	// Cmd+Q must fully quit. A custom app menu replaces Wails' AppMenu role,
	// so without this accelerator macOS has nothing bound to Quit.
	appMenu.AddText(labels.Quit, keys.CmdOrCtrl("q"), func(_ *menu.CallbackData) {
		a.quitApp()
	})

	// A custom menu replaces the macOS defaults. Without the standard Edit
	// role, the webview never receives Cmd+C, Cmd+V, Cmd+X, Cmd+A, or Cmd+Z.
	// https://wails.io/docs/reference/menus
	m.Append(menu.EditMenu())

	winTitle, minLabel := windowMenuLabels(locale)
	_, fullscreenLabel := viewMenuLabels(locale, a != nil && a.windowFullscreen)
	winMenu := m.AddSubmenu(winTitle)
	winMenu.AddText(minLabel, keys.CmdOrCtrl("m"), func(_ *menu.CallbackData) {
		a.minimiseWindow()
	})
	winMenu.AddSeparator()
	// Control-Command-F is the macOS shortcut for Enter/Exit Full Screen.
	winMenu.AddText(fullscreenLabel, keys.Combo("f", keys.ControlKey, keys.CmdOrCtrlKey), func(_ *menu.CallbackData) {
		a.toggleFullscreen()
	})
	return m
}

// macWindowChrome keeps the standard macOS title bar and enables the green
// traffic-light button. Wails v2.16 leaves that button disabled when Mac is
// nil (zoomable stays 0). TitleBarDefault does not hide the title or draw
// content under the bar, so the page stays below the native title.
func macWindowChrome() *mac.Options {
	return &mac.Options{
		TitleBar:    mac.TitleBarDefault(),
		DisableZoom: false,
	}
}

func (a *App) menuLocale() string {
	if a == nil {
		return ""
	}
	return a.uiLocale
}

func closeWindowLabel(locale string) string {
	switch strings.ToLower(strings.TrimSpace(locale)) {
	case "zh-cn", "zh":
		return "关闭窗口"
	default:
		return "Close Window"
	}
}

func windowMenuLabels(locale string) (title, minimize string) {
	switch strings.ToLower(strings.TrimSpace(locale)) {
	case "zh-cn", "zh":
		return "窗口", "最小化"
	default:
		return "Window", "Minimize"
	}
}

func viewMenuLabels(locale string, fullscreen bool) (title, item string) {
	switch strings.ToLower(strings.TrimSpace(locale)) {
	case "zh-cn", "zh":
		title = "视图"
		item = "进入全屏"
		if fullscreen {
			item = "退出全屏"
		}
	default:
		title = "View"
		item = "Enter Full Screen"
		if fullscreen {
			item = "Exit Full Screen"
		}
	}
	return title, item
}

// toggleFullscreen follows the View menu label. WindowFullscreen is a no-op
// when the window is already fullscreen, so a green-button change that the
// menu has not seen yet updates the label without leaving fullscreen.
func (a *App) toggleFullscreen() {
	if a == nil || a.ctx == nil {
		return
	}
	if a.windowFullscreen {
		runtime.WindowUnfullscreen(a.ctx)
		a.windowFullscreen = false
	} else {
		runtime.WindowFullscreen(a.ctx)
		a.windowFullscreen = true
	}
	a.syncApplicationMenu(productTitle(a.uiLocale))
}
