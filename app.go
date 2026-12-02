package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	goruntime "runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"

	"github.com/mushroom11s/tailcat-box/internal/adapter"
	"github.com/mushroom11s/tailcat-box/internal/appinfo"
	"github.com/mushroom11s/tailcat-box/internal/autostart"
	"github.com/mushroom11s/tailcat-box/internal/chat"
	"github.com/mushroom11s/tailcat-box/internal/derpscan"
	"github.com/mushroom11s/tailcat-box/internal/deskcap"
	"github.com/mushroom11s/tailcat-box/internal/hostbar"
	"github.com/mushroom11s/tailcat-box/internal/hotkey"
	"github.com/mushroom11s/tailcat-box/internal/linuxwebview"
	"github.com/mushroom11s/tailcat-box/internal/miao"
	"github.com/mushroom11s/tailcat-box/internal/migrate"
	"github.com/mushroom11s/tailcat-box/internal/notify"
	"github.com/mushroom11s/tailcat-box/internal/remote"
	"github.com/mushroom11s/tailcat-box/internal/screenshare"
	"github.com/mushroom11s/tailcat-box/internal/screenwin"
	"github.com/mushroom11s/tailcat-box/internal/service"
	"github.com/mushroom11s/tailcat-box/internal/session"
	"github.com/mushroom11s/tailcat-box/internal/settings"
	"github.com/mushroom11s/tailcat-box/internal/sshdesk"
	"github.com/mushroom11s/tailcat-box/internal/store"
	"github.com/mushroom11s/tailcat-box/internal/sysinfo"
	"github.com/mushroom11s/tailcat-box/internal/tray"
	"github.com/mushroom11s/tailcat-box/internal/update"
	"github.com/mushroom11s/tailcat-box/internal/winchrome"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

const (
	tailcatEventName        = "tailcat:event"
	updateEventName         = "tailcat:update"
	updateProgressEventName = "tailcat:update-progress"
	updateCheckInterval     = 24 * time.Hour
	configDirName           = "tailcat-box"
	legacyConfigDirName     = "tailcat-desktop-client"
	// windowTitle is the native OS caption. It stays English when the UI
	// locale changes the sidebar brand and tray name.
	windowTitle = "Tailcat Box"
)

// productTitle is the tray name, and on macOS the system menu name, for a UI locale.
func productTitle(locale string) string {
	switch strings.ToLower(strings.TrimSpace(locale)) {
	case "zh-cn", "zh":
		return "猫砂盆"
	default:
		return windowTitle
	}
}

// App is the Wails-bound application. The UI talks only to these methods.
type App struct {
	ctx        context.Context
	svc        *service.Service
	svcAdapter adapter.TailcatAdapter
	rooms      *chat.Manager
	miao       *miao.Service
	remote     *remote.Service
	derp       *derpscan.Manager
	keys       *store.Store
	tray       *tray.Controller
	trayIcon   []byte
	settings   *settings.Store
	hotkeys    *hotkey.Hook
	// quitting is set before a real quit so closing the main window can hide
	// to the tray instead of exiting, without trapping the Quit menu.
	quitting atomic.Bool
	ssh      *sshdesk.Store
	sshMu    sync.Mutex
	remoteMu sync.Mutex
	// remoteKey is the saved key currently hosting remote control.
	// A named key can listen in only one place at a time.
	remoteKey  string
	sshSession string
	// portKeys tracks named keys currently listening on port-serve sessions
	// so chat rooms and port serves cannot share the same key at once.
	portKeyMu sync.Mutex
	portKeys  map[string]string // sessionID -> keyName
	updates   *update.Checker
	updateMu  sync.Mutex
	// updateProgMu guards in-flight download UI state so GetUpdateStatus
	// can report progress after Settings unmounts mid-download.
	updateProgMu      sync.Mutex
	updateDownloading bool
	updateProgressPct int
	uiLocale          string
	// windowFullscreen tracks the View menu label (Enter vs Exit Full Screen).
	// The native window title stays windowTitle in both states.
	windowFullscreen bool
	startedAt        time.Time
}

// ClientInfo is desktop-client metadata shown on Settings.
type ClientInfo struct {
	StartedAt       string
	AppVersion      string
	TailcatVersion  string
	LastUpdateCheck string
}

// UpdateStatus is the in-app update card: cached GitHub release plus this build.
type UpdateStatus struct {
	CurrentVersion  string
	LatestVersion   string
	LatestTag       string
	UpdateAvailable bool
	Notes           string
	ReleaseURL      string
	AssetName       string
	DownloadURL     string
	LastChecked     string
	Status          string
	Error           string
	DownloadedPath  string
	ProgressPercent int
	Platform        string
}

// UpdateProgress is emitted on tailcat:update-progress while a zip downloads.
type UpdateProgress struct {
	Received int64
	Total    int64
	Percent  int
}

// SystemInfo is host metadata shown on Settings.
type SystemInfo struct {
	OSVersion              string
	LaunchAtLogin          bool
	LaunchAtLoginSupported bool
	ReceiveBetaUpdates     bool
	NetworkOnline          bool
	NetworkSummary         string
}

func newAdapters() (adapter.TailcatAdapter, adapter.ChatAdapter) {
	if strings.EqualFold(os.Getenv("TAILCAT_ADAPTER"), "fake") {
		f := adapter.NewFake()
		return f, f
	}
	r := adapter.NewReal()
	return r, r
}

func newKeyStore() *store.Store {
	if dir := os.Getenv("TAILCAT_KEYS_DIR"); dir != "" {
		return store.New(dir)
	}
	root, conf, err := appConfigDir()
	if err != nil {
		return store.New("keys")
	}
	s := store.New(filepath.Join(root, "keys"))
	s.ExtraDir = filepath.Join(conf, "tailcat", "keys")
	return s
}

func newSettingsStore() *settings.Store {
	dir := os.Getenv("TAILCAT_SETTINGS_DIR")
	if dir == "" {
		root, _, err := appConfigDir()
		if err != nil {
			dir = "settings"
		} else {
			dir = root
		}
	}
	s, err := settings.Load(dir)
	if err != nil {
		return settings.New(dir)
	}
	return s
}

// chooseConfigDir picks the app config directory. New installs use nextName.
// An existing legacyName directory is kept when nextName does not exist yet.
func chooseConfigDir(base, nextName, legacyName string, exists func(string) bool) string {
	next := filepath.Join(base, nextName)
	if exists(next) {
		return next
	}
	legacy := filepath.Join(base, legacyName)
	if exists(legacy) {
		return legacy
	}
	return next
}

func dirExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// appConfigDir returns the config root and the OS user-config directory.
// The root is <user-config>/tailcat-box, or the legacy tailcat-desktop-client
// directory when that is the only one present.
func appConfigDir() (root string, userConfig string, err error) {
	userConfig, err = os.UserConfigDir()
	if err != nil {
		return "", "", err
	}
	root = chooseConfigDir(userConfig, configDirName, legacyConfigDirName, dirExists)
	return root, userConfig, nil
}

// SetUILocale applies the product name and menu captions for locale to the
// tray and, on macOS, the system menu bar. The native window title stays windowTitle.
func (a *App) SetUILocale(locale string) {
	a.uiLocale = locale
	title := productTitle(locale)
	if a.tray != nil {
		a.tray.SetProductName(title, title)
		a.tray.SetLocale(locale)
	}
	hostbar.ApplyLocale(locale)
	if a.ctx == nil {
		return
	}
	runtime.WindowSetTitle(a.ctx, windowTitle)
	a.syncApplicationMenu(title)
}

// SetTrayUnread paints a red mark on the tray cat while the user has unread
// chat messages, and clears it when there are none.
func (a *App) SetTrayUnread(unread bool) {
	if a == nil || a.tray == nil {
		return
	}
	a.tray.SetUnread(unread)
}

// NewApp creates a new App application struct.
// The default adapter is the embedded Tailcat library; set TAILCAT_ADAPTER=fake
// for offline UI demos and tests.
func NewApp() *App {
	keys := newKeyStore()
	ad, chatAd := newAdapters()
	svc := service.New(ad)
	rooms := chat.NewManager(chatAd, chatDataDir())
	shares := miao.New(chatAd, miaoDataDir())
	// Remote gets its own Tailcat stack. A chat room then cannot reset or
	// block a remote visit by sharing the room map, lock, or relay settings.
	remoteAd := chatAd
	if !strings.EqualFold(os.Getenv("TAILCAT_ADAPTER"), "fake") {
		remoteAd = adapter.NewReal()
	}
	desk := remote.New(remoteAd)
	settingsStore := newSettingsStore()
	if n := settingsStore.ChunkStreams(); n > 0 {
		miao.SetChunkStreams(n)
	}
	a := &App{
		svc:        svc,
		svcAdapter: ad,
		rooms:      rooms,
		miao:       shares,
		remote:     desk,
		keys:       keys,
		settings:   settingsStore,
		ssh:        newSSHStore(),
		portKeys:   map[string]string{},
		trayIcon:   tray.DefaultIcon,
		startedAt:  time.Now(),
	}
	a.derp = a.newDERPScanner()
	a.applyNet()
	return a
}

func newSSHStore() *sshdesk.Store {
	dir := os.Getenv("TAILCAT_SETTINGS_DIR")
	if dir == "" {
		root, _, err := appConfigDir()
		if err != nil {
			dir = "settings"
		} else {
			dir = root
		}
	}
	return sshdesk.New(dir)
}

func chatDataDir() string {
	if dir := os.Getenv("TAILCAT_CHAT_DIR"); dir != "" {
		return dir
	}
	conf, err := os.UserConfigDir()
	if err != nil {
		return filepath.Join(".", configDirName, "chat")
	}
	return filepath.Join(conf, configDirName, "chat")
}

func miaoDataDir() string {
	if dir := os.Getenv("TAILCAT_MIAO_DIR"); dir != "" {
		return dir
	}
	conf, err := os.UserConfigDir()
	if err != nil {
		return filepath.Join(".", configDirName, "miao")
	}
	return filepath.Join(conf, configDirName, "miao")
}

// startup is called when the app starts. The context is saved
// so we can call the runtime methods.
func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	screenwin.Attach(ctx)
	linuxwebview.EnableMedia()
	runtime.OnNotificationResponse(ctx, a.onNotification)
	a.tray = tray.New(a.showWindow, a.quitApp, a.activeSessionCount)
	a.tray.SetHide(a.hideWindow)
	a.tray.SetNavigate(a.navigate)
	if a.uiLocale != "" {
		title := productTitle(a.uiLocale)
		a.tray.SetProductName(title, title)
		a.tray.SetLocale(a.uiLocale)
		a.syncApplicationMenu(title)
	}
	a.tray.Start(a.trayIcon)
	a.syncLaunchAtLogin()
	winchrome.RoundCorners(windowTitle)
	go a.forwardEvents()
	a.startWindowHotkeys()
	go a.maybeRecordDailyUpdateCheck()
	go a.restoreSSH()
	go a.restoreRemote()
	go a.runDERPScanner(ctx)
}

func (a *App) shutdown(ctx context.Context) {
	if a.remote != nil {
		a.remote.End()
	}
	screenwin.CloseAll()
	if a.hotkeys != nil {
		a.hotkeys.Stop()
	}
	if a.derp != nil {
		a.derp.Close()
	}
	if a.miao != nil {
		a.miao.Close()
	}
	if a.rooms != nil {
		a.rooms.StopAll()
	}
	_ = ctx
}

func (a *App) maybeRecordDailyUpdateCheck() {
	if a.settings == nil {
		return
	}
	cached := a.GetUpdateStatus()
	if cached.LastChecked != "" || cached.UpdateAvailable {
		a.emitUpdate(cached)
	}
	if updateCooling(a.settings.UpdateState(), time.Now()) {
		return
	}
	_, last := a.settings.Snapshot()
	if !last.IsZero() && time.Since(last) < updateCheckInterval {
		return
	}
	_, _ = a.CheckForUpdate()
}

// WindowHotkeys is the pair that shows the window and hides it to the tray.
type WindowHotkeys struct {
	Wake  string
	Close string
}

func (a *App) startWindowHotkeys() {
	a.hotkeys = hotkey.Start(a.wakeWindow, a.hideWindow, a.toggleWindow)
	wake, close := a.effectiveWindowHotkeys()
	if err := a.hotkeys.Set(wake, close); err != nil && (wake != hotkey.DefaultWake || close != hotkey.DefaultClose) {
		_ = a.hotkeys.Set(hotkey.DefaultWake, hotkey.DefaultClose)
	}
}

func (a *App) effectiveWindowHotkeys() (string, string) {
	wake, close := hotkey.DefaultWake, hotkey.DefaultClose
	if a.settings == nil {
		return wake, close
	}
	savedWake, savedClose := a.settings.WindowHotkeys()
	if savedWake != "" {
		wake = savedWake
	}
	if savedClose != "" {
		close = savedClose
	}
	if wake == "Ctrl+Alt+Shift+T" && close == hotkey.DefaultClose {
		wake = hotkey.DefaultWake
	}
	if _, _, err := hotkey.Normalize(wake, close); err != nil {
		return hotkey.DefaultWake, hotkey.DefaultClose
	}
	return wake, close
}

// GetWindowHotkeys returns the chords used to show and hide the window.
func (a *App) GetWindowHotkeys() WindowHotkeys {
	wake, close := a.effectiveWindowHotkeys()
	return WindowHotkeys{Wake: wake, Close: close}
}

// SetWindowHotkeys stores a wake/close pair that does not collide with the menu or the system.
func (a *App) SetWindowHotkeys(wake, close string) error {
	wake, close, err := hotkey.Normalize(wake, close)
	if err != nil {
		return err
	}
	if a.hotkeys != nil {
		if err := a.hotkeys.Set(wake, close); err != nil {
			return err
		}
	}
	if a.settings != nil {
		return a.settings.SetWindowHotkeys(wake, close)
	}
	return nil
}

// HoldWindowHotkeys unregisters the chords while a new one is being captured.
func (a *App) HoldWindowHotkeys(hold bool) error {
	if a.hotkeys == nil {
		return nil
	}
	return a.hotkeys.Hold(hold)
}

func (a *App) wakeWindow() {
	if a.ctx == nil {
		return
	}
	runtime.WindowUnminimise(a.ctx)
	a.showWindow()
}

func (a *App) toggleWindow() {
	if hotkey.WindowShown(windowTitle) {
		a.hideWindow()
		return
	}
	a.wakeWindow()
}

// RaisePrompt brings a connection-request window above this app.
func (a *App) RaisePrompt(title string) {
	hotkey.RaiseWindow(title)
}

func (a *App) showWindow() {
	if a.ctx == nil {
		return
	}
	// ShowApplication undoes Cmd+H / NSApp hide; WindowShow alone is not enough.
	runtime.Show(a.ctx)
	runtime.WindowShow(a.ctx)
	hotkey.NoteShown(true)
}

// onNotification brings the window forward and opens the view stored on the notice.
func (a *App) onNotification(result runtime.NotificationResult) {
	if a.ctx == nil {
		return
	}
	runtime.WindowUnminimise(a.ctx)
	a.showWindow()
	target, ok := notify.TargetFromUserInfo(result.Response.UserInfo)
	if !ok {
		return
	}
	runtime.EventsEmit(a.ctx, notify.OpenEvent, target)
}

func (a *App) hideWindow() {
	if a.ctx == nil {
		return
	}
	a.closeExtraWindows()
	runtime.WindowHide(a.ctx)
	hotkey.NoteShown(false)
}

// hideApp is Cmd+H: hide the whole application (dock stays, windows leave the screen).
func (a *App) hideApp() {
	if a.ctx == nil {
		return
	}
	runtime.Hide(a.ctx)
}

func (a *App) minimiseWindow() {
	if a.ctx == nil {
		return
	}
	runtime.WindowMinimise(a.ctx)
}

// navigate shows the window and asks the frontend to open page.
// The body runs on a fresh goroutine so Darwin NSMenu / app-menu callbacks
// can return before Wails touches the window or emits into the webview.
// Synchronous EventsEmit inside an AppKit menu action aborts on macOS.
func (a *App) navigate(page string) {
	pageCopy := page
	go func() {
		a.showWindow()
		if a.ctx == nil {
			return
		}
		runtime.EventsEmit(a.ctx, tray.NavigateEvent, pageCopy)
	}()
}

func (a *App) quitApp() {
	if a.ctx == nil {
		return
	}
	a.quitting.Store(true)
	a.closeExtraWindows()
	runtime.Quit(a.ctx)
}

// beforeClose runs when the main window is asked to close. With a tray icon
// that hides the app instead of exiting, and the remote window has to go too.
// Returning true cancels the quit.
func (a *App) beforeClose(ctx context.Context) bool {
	a.closeExtraWindows()
	if a.remote != nil && !a.quitting.Load() {
		a.remote.Release()
	}
	// Windows no longer hides by itself, so the close button comes through here.
	// Other systems already hide on their own; cancelling their quit would trap the app.
	if goruntime.GOOS != "windows" || a.quitting.Load() || !tray.Available() {
		return false
	}
	runtime.WindowHide(ctx)
	hotkey.NoteShown(false)
	return true
}

// closeExtraWindows closes the remote-control and screen-share windows.
// They are separate from the main window, so hiding or quitting would leave them up.
func (a *App) closeExtraWindows() {
	if a.ctx != nil {
		runtime.EventsEmit(a.ctx, "tailcat:app-hide")
	}
	screenwin.CloseAll()
}

func (a *App) activeSessionCount() int {
	n := 0
	for _, sess := range a.ListSessions() {
		if sess.Status != session.StatusStopped {
			n++
		}
	}
	return n
}

func (a *App) forwardEvents() {
	emit := func(ev adapter.Event) {
		if a.tray != nil {
			a.tray.Refresh()
		}
		if a.ctx == nil {
			return
		}
		runtime.EventsEmit(a.ctx, tailcatEventName, ev)
	}
	go func() {
		for ev := range a.svc.Events() {
			emit(ev)
		}
	}()
	if a.miao != nil {
		go func() {
			for ev := range a.miao.Events() {
				emit(ev)
			}
		}()
	}
	if a.remote != nil {
		go func() {
			for ev := range a.remote.Events() {
				emit(ev)
			}
		}()
	}
	if a.rooms == nil {
		return
	}
	for ev := range a.rooms.Events() {
		if ev.Kind == "relay-share" {
			_ = a.acceptRelayShare(ev.Data, true)
			continue
		}
		emit(ev)
	}
}

// Greet returns a greeting for the given name (Wails template leftover until Task 6 UI).
func (a *App) Greet(name string) string {
	return fmt.Sprintf("Hello %s, It's show time!", name)
}

// StartPipeServe starts an ephemeral pipe serve session.
func (a *App) StartPipeServe() (session.Session, error) {
	return a.svc.StartPipeServe()
}

// DialPipe connects to addr and writes payload.
func (a *App) DialPipe(addr string, payload string) (session.Session, error) {
	return a.svc.DialPipe(addr, payload)
}

// StartPortServe starts a TCP port serve session.
// keyName selects a saved identity+PSK so the tc… address stays stable across restarts.
// Empty keyName is ephemeral (new address each start).
func (a *App) StartPortServe(mappings []adapter.PortMapping, keyName string) (session.Session, error) {
	keyName = strings.TrimSpace(keyName)
	opts := adapter.PortServeOpts{AccessLog: serveAccessLog(mappings)}
	if keyName != "" {
		if err := a.keyTaken(keyName); err != nil {
			return session.Session{}, err
		}
		raw, err := a.keys.ReadRaw(keyName)
		if err != nil {
			return session.Session{}, err
		}
		material, err := roomKeyMaterial(raw)
		if err != nil {
			return session.Session{}, err
		}
		opts.IdentityJSON = material
		opts.Region = keyRegion(raw)
		opts.OnPinned = func(pinned string) {
			_ = a.keys.SetPrivateKey(keyName, pinned)
		}
	}
	sess, err := a.svc.StartPortServe(mappings, opts)
	if err != nil {
		return sess, err
	}
	if keyName != "" && sess.ID != "" {
		a.portKeyMu.Lock()
		if a.portKeys == nil {
			a.portKeys = map[string]string{}
		}
		a.portKeys[sess.ID] = keyName
		a.portKeyMu.Unlock()
	}
	return sess, nil
}

func serveAccessLog(mappings []adapter.PortMapping) bool {
	for _, m := range mappings {
		if m.AccessLog {
			return true
		}
	}
	return false
}

func (a *App) roomUsesKey(key string) bool {
	if a == nil || a.rooms == nil || key == "" {
		return false
	}
	for _, id := range a.rooms.Order() {
		if name, ok := a.rooms.KeyName(id); ok && name == key {
			return true
		}
	}
	return false
}

func (a *App) remoteUsesKey(key string) bool {
	if a == nil || key == "" {
		return false
	}
	a.remoteMu.Lock()
	defer a.remoteMu.Unlock()
	return a.remoteKey == key
}

// keyTaken reports when a saved key is already listening somewhere else.
// The same key is one Tailcat identity, so a second listener would share its address.
func (a *App) keyTaken(key string) error {
	switch {
	case a.roomUsesKey(key):
		return fmt.Errorf("That key is already listening in a chat room.")
	case a.remoteUsesKey(key):
		return fmt.Errorf("That key is already used for remote control.")
	case a.portUsesKey(key):
		return fmt.Errorf("That key is already listening on a port serve.")
	default:
		return nil
	}
}

func (a *App) portUsesKey(key string) bool {
	if a == nil || key == "" {
		return false
	}
	a.portKeyMu.Lock()
	defer a.portKeyMu.Unlock()
	for _, name := range a.portKeys {
		if name == key {
			return true
		}
	}
	return false
}

func (a *App) clearPortKey(sessionID string) {
	if a == nil || sessionID == "" {
		return
	}
	a.portKeyMu.Lock()
	delete(a.portKeys, sessionID)
	a.portKeyMu.Unlock()
}

// StartForward starts local TCP forwards to addr.
// When openBrowser is true, the system browser opens to the first local listener after it is ready.
func (a *App) StartForward(addr string, mappings []adapter.PortMapping, openBrowser bool) (session.Session, error) {
	return a.svc.StartForward(addr, mappings, openBrowser)
}

// StartBrowse local-forwards port 80 and reports a local URL.
func (a *App) StartBrowse(addr string) (session.Session, error) {
	return a.svc.StartBrowse(addr)
}

// StartPing pings addr; untilDirect keeps going until a direct path is reported.
func (a *App) StartPing(addr string, untilDirect bool) (session.Session, error) {
	return a.svc.StartPing(addr, untilDirect)
}

// ParseAddr returns JSON describing a tailcat address.
func (a *App) ParseAddr(raw string) (string, error) {
	return a.svc.ParseAddr(raw)
}

// ResolveAddr returns a self-contained equivalent of raw.
func (a *App) ResolveAddr(raw string) (string, error) {
	return a.svc.ResolveAddr(raw)
}

// ListKeys lists saved keys.
func (a *App) ListKeys() ([]store.KeyInfo, error) {
	return a.keys.List()
}

// CreateKey generates and saves a named key.
func (a *App) CreateKey(name string, client bool, region string) (string, error) {
	material, err := a.svcAdapter.GeneratePrivateKeyJSON()
	if err != nil {
		return "", err
	}
	return a.keys.Create(name, store.CreateOpts{Client: client, Region: region, PrivateKeyJSON: material})
}

// DeleteKey removes a named key from the app key directory.
func (a *App) DeleteKey(name string) error {
	return a.keys.Delete(name)
}

// RenameKey renames a saved app key and updates rooms that still use the old name.
func (a *App) RenameKey(oldName, newName string) error {
	if a.keys == nil {
		return fmt.Errorf("key store unavailable")
	}
	if err := a.keys.Rename(oldName, newName); err != nil {
		return err
	}
	oldName = strings.TrimSpace(oldName)
	newName = strings.TrimSpace(newName)
	if a.rooms != nil {
		a.rooms.RenameKey(oldName, newName)
	}
	a.portKeyMu.Lock()
	for id, name := range a.portKeys {
		if name == oldName {
			a.portKeys[id] = newName
		}
	}
	a.portKeyMu.Unlock()
	return nil
}

// StopSession stops a running session.
func (a *App) StopSession(id string) error {
	err := a.svc.Stop(id)
	a.clearPortKey(id)
	return err
}

// ListSessions returns a snapshot of all sessions.
func (a *App) ListSessions() []session.Session {
	out := a.svc.List()
	if a.rooms != nil {
		out = append(out, a.rooms.Sessions()...)
	}
	if a.miao != nil {
		out = append(out, a.miao.Sessions()...)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.Before(out[j].CreatedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func roomKeyMaterial(raw []byte) (string, error) {
	var wrap struct {
		PrivateKey json.RawMessage `json:"PrivateKey"`
		Private    json.RawMessage `json:"Private"`
	}
	if err := json.Unmarshal(raw, &wrap); err != nil {
		return "", fmt.Errorf("saved key is not a Tailcat private key")
	}
	if len(wrap.PrivateKey) > 0 && string(wrap.PrivateKey) != "null" {
		return string(wrap.PrivateKey), nil
	}
	if len(wrap.Private) > 0 && string(wrap.Private) != "null" {
		return string(raw), nil
	}
	return "", fmt.Errorf("saved key is not a Tailcat private key")
}

// keyRegion returns the region saved with an app key, if any.
func keyRegion(raw []byte) string {
	var rec struct {
		Region string `json:"Region"`
	}
	_ = json.Unmarshal(raw, &rec)
	return strings.TrimSpace(rec.Region)
}

func (a *App) chatOpts(keyName string) (chat.StartOpts, error) {
	net := a.svc.NetworkOpts()
	opts := chat.StartOpts{Region: net.Region, DERPMapURL: net.DERPMapURL, KeyName: strings.TrimSpace(keyName)}
	if opts.KeyName == "" {
		return opts, nil
	}
	raw, err := a.keys.ReadRaw(opts.KeyName)
	if err != nil {
		return chat.StartOpts{}, err
	}
	material, err := roomKeyMaterial(raw)
	if err != nil {
		return chat.StartOpts{}, err
	}
	opts.PrivateKeyJSON = material
	return opts, nil
}

func (a *App) StartChatRoom(keyName string) (session.Session, error) {
	opts, err := a.chatOpts(keyName)
	if err != nil {
		return session.Session{}, err
	}
	if opts.KeyName != "" {
		if a.remoteUsesKey(opts.KeyName) {
			return session.Session{}, fmt.Errorf("That key is already used for remote control.")
		}
		if a.portUsesKey(opts.KeyName) {
			return session.Session{}, fmt.Errorf("That key is already listening on a port serve.")
		}
	}
	return a.rooms.Start(opts)
}

func (a *App) ConnectChatPeer(roomID string, addr string) error {
	return a.rooms.Connect(roomID, addr)
}

func (a *App) SendChatText(roomID string, body string, burn bool, ttlSec int) error {
	return a.rooms.SendText(roomID, body, burn, ttlSec)
}

func (a *App) SendChatFile(roomID string, path string, burn bool, ttlSec int) (string, error) {
	return a.rooms.SendFile(roomID, path, burn, ttlSec)
}

// SendChatFileBytes writes a pasted file to a scratch path and sends it with
// SendChatFile. The scratch file is removed when the send finishes.
func (a *App) SendChatFileBytes(roomID, name, mime, dataBase64 string, burn bool, ttlSec int) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(dataBase64)
	if err != nil {
		return "", err
	}
	path, err := chat.WritePasteFile(name, mime, raw)
	if err != nil {
		return "", err
	}
	id, err := a.rooms.SendFile(roomID, path, burn, ttlSec)
	if err != nil {
		chat.RemovePasteFile(path)
		return "", err
	}
	return id, nil
}

// CaptureDesk returns one JPEG frame of this computer's desktop, base64-encoded.
// It only runs while this computer is the live remote host, so listening alone
// does not capture. There is no screen picker.
func (a *App) CaptureDesk(maxW, maxH int) (string, error) {
	if a.remote == nil {
		return "", deskcap.ErrUnavailable
	}
	view := a.remote.Current()
	if view.Role != "host" || view.State != "live" {
		return "", deskcap.ErrUnavailable
	}
	if maxW < 320 {
		maxW = 320
	}
	if maxH < 180 {
		maxH = 180
	}
	if maxW > 1920 {
		maxW = 1920
	}
	if maxH > 1080 {
		maxH = 1080
	}
	raw, err := deskcap.JPEG(maxW, maxH)
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(raw), nil
}

// StartScreenGrab sends the desktop with the same DXGI and H.264 path as
// remote control. The page forwards each frame on the screen-share call.
func (a *App) StartScreenGrab() error {
	if a.remote != nil {
		view := a.remote.Current()
		if view.Role == "host" && view.State == "live" {
			return screenshare.ErrUnavailable
		}
	}
	return screenshare.Start(a.ctx)
}

// StopScreenGrab ends the chat screen grab and releases the encoder.
func (a *App) StopScreenGrab() {
	screenshare.Stop()
}

// SendChatVoice sends a port 103 voice note. audioBase64 is standard base64 of the
// audio bytes. Burn follows the composer choice.
func (a *App) SendChatVoice(roomID string, mime string, durationSec int, audioBase64 string, burn bool, ttlSec int) error {
	audio, err := decodeVoiceBase64(audioBase64)
	if err != nil {
		return err
	}
	return a.rooms.SendVoice(roomID, mime, durationSec, audio, burn, ttlSec)
}

// SendChatSignal sends one port 100 WebRTC control envelope. metaJSON is the
// control object (rtc-offer, rtc-answer, or rtc-hangup). The payload is empty.
func (a *App) SendChatSignal(roomID string, metaJSON string) error {
	return a.rooms.SendSignal(roomID, metaJSON)
}

// RecordChatCall adds a local call record (voice, video, or screen) to the
// room transcript when a call ends. outcome is completed, declined, cancelled,
// missed, or failed. Each side records its own view; nothing is sent.
func (a *App) RecordChatCall(roomID string, mode string, outcome string, outgoing bool, durationSec int) error {
	return a.rooms.RecordCall(roomID, mode, outcome, outgoing, durationSec)
}

// DecodeChatVoice turns a voice payload the webview cannot play into WAV bytes.
// Both the input and the WAV result are standard base64 strings.
func (a *App) DecodeChatVoice(mime string, audioBase64 string) (string, error) {
	audio, err := decodeVoiceBase64(audioBase64)
	if err != nil {
		return "", err
	}
	wav, err := chat.DecodeVoiceWAV(mime, audio)
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(wav), nil
}

func decodeVoiceBase64(s string) ([]byte, error) {
	if s == "" {
		return nil, nil
	}
	raw, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return nil, fmt.Errorf("voice audio is not base64: %w", err)
	}
	return raw, nil
}

func (a *App) DiscardChatMessage(roomID string, id string) error {
	return a.rooms.Discard(roomID, id)
}

func (a *App) ResendChatFile(roomID string, id string) error {
	return a.rooms.Resend(roomID, id)
}

func (a *App) SaveChatFile(roomID string, id string) error {
	if a.ctx == nil {
		return fmt.Errorf("save dialog requires a running window")
	}
	name, err := a.rooms.FileName(roomID, id)
	if err != nil {
		return err
	}
	dest, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{DefaultFilename: name})
	if err != nil || dest == "" {
		return err
	}
	return a.rooms.CopyFile(roomID, id, dest)
}

func (a *App) RestartChatRoom(roomID string, keyName string) (session.Session, error) {
	if strings.TrimSpace(roomID) == "" {
		return session.Session{}, chat.ErrNoRoom
	}
	opts, err := a.chatOpts(keyName)
	if err != nil {
		return session.Session{}, err
	}
	if opts.KeyName != "" {
		if a.remoteUsesKey(opts.KeyName) {
			return session.Session{}, fmt.Errorf("That key is already used for remote control.")
		}
		if a.portUsesKey(opts.KeyName) {
			return session.Session{}, fmt.Errorf("That key is already listening on a port serve.")
		}
	}
	sess, err := a.rooms.Restart(roomID, opts)
	if sess.ID != "" {
		return sess, nil
	}
	return sess, err
}

// SetChatRelay restarts this room on another relay.
// The token is "", "region:<code>", or "scan:<id>". The room keeps its key.
func (a *App) SetChatRelay(roomID string, token string) (session.Session, error) {
	if strings.TrimSpace(roomID) == "" {
		return session.Session{}, chat.ErrNoRoom
	}
	key, ok := a.rooms.KeyName(roomID)
	if !ok {
		return session.Session{}, chat.ErrUnknownRoom
	}
	opts, err := a.chatOpts(key)
	if err != nil {
		return session.Session{}, err
	}
	net, err := a.remoteRelayNet(token)
	if err != nil {
		return session.Session{}, err
	}
	opts.Region = net.Region
	opts.DERPMapURL = net.DERPMapURL
	sess, err := a.rooms.Restart(roomID, opts)
	if sess.ID != "" {
		return sess, nil
	}
	return sess, err
}

func (a *App) StopChatRoom(roomID string) error {
	return a.rooms.Stop(roomID)
}

// MiaoFileInput is one file for a 喵传 share. Path is a local file. DataBase64 is used when Path is empty.
type MiaoFileInput struct {
	Name       string `json:"name"`
	Path       string `json:"path"`
	DataBase64 string `json:"dataBase64"`
}

// StartMiaoShare listens on Tailcat and returns the join payload.
// Shares up to 300 MiB are copied into app temp. Larger path-backed shares
// stay on the original files. forever ignores ttlDays. maxDownloads 0 means unlimited.
func (a *App) StartMiaoShare(files []MiaoFileInput, ttlDays int, forever bool, maxDownloads int) (miao.Snapshot, error) {
	if a.miao == nil {
		return miao.Snapshot{}, fmt.Errorf("share storage is not configured")
	}
	sources := make([]miao.Source, 0, len(files))
	for _, file := range files {
		src := miao.Source{Name: file.Name, Path: strings.TrimSpace(file.Path)}
		if src.Path == "" && file.DataBase64 != "" {
			raw, err := base64.StdEncoding.DecodeString(file.DataBase64)
			if err != nil {
				return miao.Snapshot{}, fmt.Errorf("file data is not base64")
			}
			src.Data = raw
		}
		sources = append(sources, src)
	}
	lim := miao.Limits{MaxDownloads: maxDownloads}
	if forever {
		lim.TTLDays = 0
	} else {
		if ttlDays < 1 || ttlDays > 3650 {
			return miao.Snapshot{}, miao.ErrBadDays
		}
		lim.TTLDays = ttlDays
		lim.TTL = time.Duration(ttlDays) * 24 * time.Hour
	}
	net := adapter.NetworkOpts{}
	if a.svc != nil {
		net = a.svc.NetworkOpts()
	}
	return a.miao.Start(sources, lim, net)
}

// StartRemoteHost listens so another Tailcat Box can ask to control this screen.
// The key is written down, so quitting the app does not throw it away.
// A permanent key keeps the same Tailcat address the next time this computer listens.
func (a *App) StartRemoteHost(permanent bool) (remote.View, error) {
	a.remoteMu.Lock()
	defer a.remoteMu.Unlock()
	return a.startRemoteHost(permanent)
}

// SetRemoteRelay restarts the live share on another relay.
// The token is "", "region:<code>", or "scan:<id>". Other connections keep their own route.
func (a *App) SetRemoteRelay(region string) (remote.View, error) {
	a.remoteMu.Lock()
	defer a.remoteMu.Unlock()
	if a.remote == nil {
		return remote.View{}, fmt.Errorf("remote control is not available")
	}
	net, err := a.remoteRelayNet(region)
	if err != nil {
		return remote.View{}, err
	}
	a.remote.SetNetwork(net)
	cur := a.remote.Current()
	if cur.Role != "host" || cur.State == "idle" || cur.State == "ended" {
		return cur, nil
	}
	saved, ok := remote.LoadKey(a.settingsDir())
	if !ok {
		return remote.View{}, fmt.Errorf("remote control is not available")
	}
	key, token, forever, resume := saved.Resume()
	if !resume {
		return remote.View{}, fmt.Errorf("remote control is not available")
	}
	return a.remote.StartHost(key, token, forever)
}

// StartRemoteHostKey listens with a saved server key.
// The same key keeps the same connection code, including after the app is closed.
func (a *App) StartRemoteHostKey(name string) (remote.View, error) {
	a.remoteMu.Lock()
	defer a.remoteMu.Unlock()
	if a.remote == nil || a.keys == nil {
		return remote.View{}, fmt.Errorf("remote control is not available")
	}
	name = strings.TrimSpace(name)
	if a.roomUsesKey(name) {
		return remote.View{}, fmt.Errorf("That key is already listening in a chat room.")
	}
	if a.portUsesKey(name) {
		return remote.View{}, fmt.Errorf("That key is already listening on a port serve.")
	}
	raw, err := a.keys.ReadRaw(name)
	if err != nil {
		return remote.View{}, err
	}
	var meta struct {
		Client bool `json:"Client"`
	}
	_ = json.Unmarshal(raw, &meta)
	if meta.Client {
		return remote.View{}, fmt.Errorf("Choose a server key.")
	}
	material, err := roomKeyMaterial(raw)
	if err != nil {
		return remote.View{}, err
	}
	fresh, err := remoteToken()
	if err != nil {
		return remote.View{}, err
	}
	token, err := a.keys.EnsureRemoteToken(name, fresh)
	if err != nil {
		return remote.View{}, err
	}
	if a.svc != nil {
		a.remote.SetNetwork(a.svc.NetworkOpts())
	}
	view, err := a.remote.StartHost(material, token, true)
	if err != nil {
		a.remoteKey = ""
		return remote.View{}, err
	}
	if err := remote.SaveKey(a.settingsDir(), remote.SavedKey{
		V:            1,
		Key:          material,
		Token:        token,
		Forever:      true,
		Active:       true,
		SessionKey:   material,
		SessionToken: token,
	}); err != nil {
		a.remote.End()
		a.remoteKey = ""
		return remote.View{}, err
	}
	a.remoteKey = name
	return view, nil
}

func (a *App) startRemoteHost(permanent bool) (remote.View, error) {
	if a.remote == nil {
		return remote.View{}, fmt.Errorf("remote control is not available")
	}
	a.remoteKey = ""
	if a.svc != nil {
		a.remote.SetNetwork(a.svc.NetworkOpts())
	}
	dir := a.settingsDir()
	saved, _ := remote.LoadKey(dir)
	newKey, newToken := "", ""
	if !permanent || saved.Key == "" || saved.Token == "" {
		var err error
		newKey, newToken, err = a.newRemoteMaterial()
		if err != nil {
			return remote.View{}, err
		}
	}
	key, token, next := saved.NextHost(permanent, newKey, newToken)
	view, err := a.remote.StartHost(key, token, permanent)
	if err != nil {
		return remote.View{}, err
	}
	if err := remote.SaveKey(dir, next); err != nil {
		a.remote.End()
		return remote.View{}, err
	}
	return view, nil
}

// restoreRemote brings the connection key back after the app is opened again.
func (a *App) restoreRemote() {
	a.remoteMu.Lock()
	defer a.remoteMu.Unlock()
	if a.remote == nil {
		return
	}
	saved, ok := remote.LoadKey(a.settingsDir())
	if !ok {
		return
	}
	key, token, forever, resume := saved.Resume()
	if !resume {
		return
	}
	if a.svc != nil {
		a.remote.SetNetwork(a.svc.NetworkOpts())
	}
	_, _ = a.remote.StartHost(key, token, forever)
}

func (a *App) newRemoteMaterial() (string, string, error) {
	keyer, ok := a.svcAdapter.(interface{ GeneratePrivateKeyJSON() (string, error) })
	if !ok {
		return "", "", fmt.Errorf("remote control is not available")
	}
	key, err := keyer.GeneratePrivateKeyJSON()
	if err != nil || strings.TrimSpace(key) == "" {
		return "", "", fmt.Errorf("remote control is not available")
	}
	token, err := remoteToken()
	if err != nil {
		return "", "", err
	}
	return key, token, nil
}

// RemoteStatus is the session still listening after the page is left and opened again.
func (a *App) RemoteStatus() remote.View {
	if a.remote == nil {
		return remote.View{State: "idle"}
	}
	return a.remote.Current()
}

func remoteToken() (string, error) {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

// ConnectRemote asks the computer at address for control.
// keyName is the saved key this computer presents, so the other side sees a stable address.
func (a *App) ConnectRemote(address, mode, keyName string) (remote.View, error) {
	a.remoteMu.Lock()
	defer a.remoteMu.Unlock()
	if a.remote == nil || a.keys == nil {
		return remote.View{}, fmt.Errorf("remote control is not available")
	}
	name := strings.TrimSpace(keyName)
	if name == "" {
		return remote.View{}, fmt.Errorf("Choose a server key.")
	}
	if a.roomUsesKey(name) {
		return remote.View{}, fmt.Errorf("That key is already listening in a chat room.")
	}
	if a.portUsesKey(name) {
		return remote.View{}, fmt.Errorf("That key is already listening on a port serve.")
	}
	raw, err := a.keys.ReadRaw(name)
	if err != nil {
		return remote.View{}, err
	}
	var meta struct {
		Client bool `json:"Client"`
	}
	_ = json.Unmarshal(raw, &meta)
	if meta.Client {
		return remote.View{}, fmt.Errorf("Choose a server key.")
	}
	material, err := roomKeyMaterial(raw)
	if err != nil {
		return remote.View{}, err
	}
	if a.svc != nil {
		a.remote.SetNetwork(a.svc.NetworkOpts())
	}
	view, err := a.remote.Connect(address, mode, material)
	if err != nil {
		a.remoteKey = ""
		return remote.View{}, err
	}
	a.remoteKey = name
	return view, nil
}

// AllowRemote lets the current request see this screen and use the keyboard and mouse.
func (a *App) AllowRemote() error {
	if a.remote == nil {
		return fmt.Errorf("remote control is not available")
	}
	return a.remote.Allow()
}

// DenyRemote refuses the current request.
func (a *App) DenyRemote() error {
	if a.remote == nil {
		return fmt.Errorf("remote control is not available")
	}
	return a.remote.Deny()
}

// EndRemote stops the session from either side.
// Ending a temporary host key forgets it. A permanent key stays for the next time.
func (a *App) EndRemote() {
	a.remoteMu.Lock()
	defer a.remoteMu.Unlock()
	if a.remote == nil {
		return
	}
	view := a.remote.Current()
	a.remote.End()
	a.remoteKey = ""
	if view.Role != "host" {
		return
	}
	dir := a.settingsDir()
	saved, ok := remote.LoadKey(dir)
	if !ok {
		return
	}
	next, drop := saved.AfterEnd()
	if drop {
		_ = remote.DeleteKey(dir)
		return
	}
	_ = remote.SaveKey(dir, next)
}

// SendRemoteSignal forwards one WebRTC signal to the other computer.
func (a *App) SendRemoteSignal(metaJSON string) error {
	if a.remote == nil {
		return fmt.Errorf("remote control is not available")
	}
	return a.remote.SendSignal(metaJSON)
}

// SendRemoteFrame sends one desktop JPEG to the computer that is controlling this screen.
func (a *App) SendRemoteFrame(jpeg string) {
	if a.remote == nil {
		return
	}
	a.remote.SendFrame(jpeg)
}

// SendRemotePing measures the live connection. The host echoes the id.
func (a *App) SendRemotePing(id string) {
	if a.remote == nil {
		return
	}
	a.remote.SendPing(id)
}

// SendRemoteInput sends one pointer or key event to the computer being controlled.
func (a *App) SendRemoteInput(input remote.Input) error {
	if a.remote == nil {
		return fmt.Errorf("remote control is not available")
	}
	return a.remote.SendInput(input)
}

// SendRemoteKey forwards one key. A new clipboard copy is pasted into the controlled computer on Ctrl+V or Cmd+V.
func (a *App) SendRemoteKey(code string, down, ctrl, alt bool) error {
	if a.remote == nil {
		return fmt.Errorf("remote control is not available")
	}
	return a.remote.HandleKey(code, down, ctrl, alt)
}

// SetRemotePicture asks the controlled computer to capture at auto, 540p, 720p, 1080p, or 1440p.
func (a *App) SetRemotePicture(id string) error {
	if a.remote == nil {
		return fmt.Errorf("remote control is not available")
	}
	return a.remote.SetPicture(id)
}

// SetRemoteFPS asks the controlled computer for 15, 30, 60, or auto frames per second.
func (a *App) SetRemoteFPS(id string) error {
	if a.remote == nil {
		return fmt.Errorf("remote control is not available")
	}
	return a.remote.SetFPS(id)
}

// SetRemotePointer chooses smart, remote, or local cursor drawing.
func (a *App) SetRemotePointer(mode string) error {
	if a.remote == nil {
		return fmt.Errorf("remote control is not available")
	}
	return a.remote.SetPointer(mode)
}

// SendRemoteSAS asks the controlled computer to open the Windows security screen.
func (a *App) SendRemoteSAS() {
	if a.remote == nil {
		return
	}
	a.remote.SendSAS()
}

// ArmRemoteKeys passes shortcuts to the controlled computer while the remote picture is focused.
func (a *App) ArmRemoteKeys(on bool) {
	if a.remote == nil {
		return
	}
	if on {
		remote.ArmKeys(a.remote.HandleKey)
		return
	}
	remote.DisarmKeys()
}

// EndMiaoShare stops the share and deletes its temp copies.
func (a *App) EndMiaoShare(id string) error {
	if a.miao == nil {
		return fmt.Errorf("Unknown share.")
	}
	return a.miao.End(id)
}

// MiaoRestoreNotes reports shares that could not come back after a restart.
func (a *App) MiaoRestoreNotes() []string {
	if a.miao == nil {
		return []string{}
	}
	notes := a.miao.RestoreNotes()
	if notes == nil {
		return []string{}
	}
	return notes
}

// MiaoShareStatus returns every share that is still listening.
func (a *App) MiaoShareStatus() []miao.Snapshot {
	if a.miao == nil {
		return []miao.Snapshot{}
	}
	list := a.miao.List()
	if list == nil {
		return []miao.Snapshot{}
	}
	return list
}

// JoinMiaoShare downloads a share into destDir. The host must stay online.
func (a *App) JoinMiaoShare(payload string, destDir string) (miao.Receipt, error) {
	if a.miao == nil {
		return miao.Receipt{}, fmt.Errorf("share storage is not configured")
	}
	net := adapter.NetworkOpts{}
	if a.svc != nil {
		net = a.svc.NetworkOpts()
	}
	parent := a.ctx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, 10*time.Minute)
	defer cancel()
	return a.miao.Join(ctx, payload, destDir, net)
}

// StartMiaoReceive begins a download and returns immediately.
// Progress arrives as tailcat events with Kind "miao-receive".
func (a *App) StartMiaoReceive(payload string, destDir string) (miao.ReceiveJob, error) {
	if a.miao == nil {
		return miao.ReceiveJob{}, fmt.Errorf("share storage is not configured")
	}
	net := adapter.NetworkOpts{}
	if a.svc != nil {
		net = a.svc.NetworkOpts()
	}
	parent := a.ctx
	if parent == nil {
		parent = context.Background()
	}
	return a.miao.StartReceive(parent, payload, destDir, net)
}

// CancelMiaoReceive stops a download that is still in progress.
func (a *App) CancelMiaoReceive(id string) error {
	if a.miao == nil {
		return miao.ErrUnknownReceive
	}
	return a.miao.CancelReceive(id)
}

// ListMiaoReceives returns in-progress downloads and partials kept after a quit.
func (a *App) ListMiaoReceives() ([]miao.ReceiveJob, error) {
	if a.miao == nil {
		return []miao.ReceiveJob{}, nil
	}
	return a.miao.ListReceives(), nil
}

// DiscardMiaoReceive deletes a failed or interrupted download and its partial files.
func (a *App) DiscardMiaoReceive(id string) error {
	if a.miao == nil {
		return miao.ErrUnknownReceive
	}
	return a.miao.DiscardReceive(id)
}

// GetMiaoChunkStreams returns the host multi-stream chunk concurrency (1–16, default 4).
func (a *App) GetMiaoChunkStreams() int {
	if a.settings != nil {
		if n := a.settings.ChunkStreams(); n > 0 {
			return miao.SetChunkStreams(n)
		}
	}
	return miao.GetChunkStreams()
}

// SetMiaoChunkStreams persists and applies host chunk-stream concurrency (clamped 1–16).
func (a *App) SetMiaoChunkStreams(n int) (int, error) {
	n = miao.SetChunkStreams(n)
	if a.settings != nil {
		if err := a.settings.SetChunkStreams(n); err != nil {
			return n, err
		}
	}
	return n, nil
}

// SetMiaoReceiveDest changes the save folder before files start writing.
func (a *App) SetMiaoReceiveDest(id string, destDir string) error {
	if a.miao == nil {
		return miao.ErrUnknownReceive
	}
	return a.miao.SetReceiveDest(id, destDir)
}

// StartRecv starts a write-only receive inbox (CLI `recv`).
func (a *App) StartRecv(inboxDir string, acceptDirs bool) (session.Session, error) {
	return a.svc.StartRecv(inboxDir, acceptDirs)
}

// StartCopy sends local files to a peer (CLI `cp`).
func (a *App) StartCopy(addr string, localPaths []string, remotePath string) (session.Session, error) {
	return a.svc.StartCopy(addr, localPaths, remotePath)
}

// StartFilesServe serves a directory over SFTP (CLI `serve files`).
func (a *App) StartFilesServe(rootDir string, mode string) (session.Session, error) {
	return a.svc.StartFilesServe(rootDir, adapter.FilesServeOpts{Mode: adapter.FileServeMode(mode)})
}

// ListRemote lists a remote path on a files peer (CLI `ls`).
func (a *App) ListRemote(addr string, path string) ([]adapter.FileEntry, error) {
	return a.svc.ListRemote(addr, path)
}

// StartSSHServe starts keyed SSH or no-auth SSH. no-auth requires confirmDangerous.
func (a *App) StartSSHServe(noAuth bool, authorizedKeys string, confirmDangerous bool) (session.Session, error) {
	return a.svc.StartSSHServe(adapter.SSHServeOpts{NoAuth: noAuth, AuthorizedKeys: authorizedKeys}, confirmDangerous)
}

// StartSSHClient dials SSH on a Tailcat peer and runs command (default whoami).
func (a *App) StartSSHClient(addr string, command string, user string, identity string) (session.Session, error) {
	return a.svc.StartSSHClient(addr, adapter.SSHClientOpts{Command: command, User: user, Identity: identity})
}

// StartSOCKS starts a local SOCKS5 proxy toward addr.
func (a *App) StartSOCKS(addr string, listen string) (session.Session, error) {
	return a.svc.StartSOCKS(addr, listen)
}

// StartExitNode serves as a Tailcat exit node.
func (a *App) StartExitNode() (session.Session, error) {
	return a.svc.StartExitNode()
}

// StartExec runs command for each incoming connection (CLI `serve exec`).
func (a *App) StartExec(command string) (session.Session, error) {
	return a.svc.StartExec(strings.Fields(command))
}

// GetNetworkSettings returns persisted region / DERP map URL.
func (a *App) GetNetworkSettings() (store.Settings, error) {
	return a.keys.LoadSettings()
}

func (a *App) settingsDir() string {
	if dir := os.Getenv("TAILCAT_SETTINGS_DIR"); dir != "" {
		return dir
	}
	root, _, err := appConfigDir()
	if err != nil {
		return "settings"
	}
	return root
}

// ExportConfig writes the current setup to a file the user chooses.
// localJSON is the webview preferences (nickname, theme, mappings, trust).
// An empty path means the save dialog was cancelled.
func (a *App) ExportConfig(localJSON, sectionsJSON string) (string, error) {
	if a.ctx == nil {
		return "", fmt.Errorf("save dialog requires a running window")
	}
	local, err := migrate.ParseLocal(localJSON)
	if err != nil {
		return "", err
	}
	keysDir := "keys"
	if a.keys != nil && a.keys.Dir != "" {
		keysDir = a.keys.Dir
	}
	bundle, err := migrate.Collect(a.settingsDir(), keysDir, local)
	if err != nil {
		return "", err
	}
	bundle = migrate.Select(bundle, parseExportSections(sectionsJSON))
	body, err := migrate.Encode(bundle)
	if err != nil {
		return "", err
	}
	dest, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
		DefaultFilename: "tailcat-box-config.json",
		Title:           "Export config",
		Filters: []runtime.FileFilter{{
			DisplayName: "Tailcat Box config (*.json)",
			Pattern:     "*.json",
		}},
	})
	if err != nil || strings.TrimSpace(dest) == "" {
		return "", err
	}
	if !strings.HasSuffix(strings.ToLower(dest), ".json") {
		dest += ".json"
	}
	if err := os.WriteFile(dest, body, 0o600); err != nil {
		return "", err
	}
	return dest, nil
}

// ImportConfig reads a config file and replaces this computer's matching setup.
// The returned JSON is the webview preferences for the page to restore.
// An empty string means the file dialog was cancelled.
func (a *App) ImportConfig() (string, error) {
	if a.ctx == nil {
		return "", fmt.Errorf("file picker requires a running window")
	}
	path, err := runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title: "Import config",
		Filters: []runtime.FileFilter{{
			DisplayName: "Tailcat Box config (*.json)",
			Pattern:     "*.json",
		}},
	})
	if err != nil || strings.TrimSpace(path) == "" {
		return "", err
	}
	return a.importConfigFile(path)
}

// ImportConfigFile imports a config the user dropped on the page.
func (a *App) ImportConfigFile(path string) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", nil
	}
	if !strings.HasSuffix(strings.ToLower(path), ".json") {
		return "", migrate.ErrNotConfig
	}
	return a.importConfigFile(path)
}

func (a *App) importConfigFile(path string) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	bundle, err := migrate.Parse(raw)
	if err != nil {
		return "", err
	}
	keysDir := "keys"
	if a.keys != nil && a.keys.Dir != "" {
		keysDir = a.keys.Dir
	}
	if err := migrate.Apply(a.settingsDir(), keysDir, bundle); err != nil {
		return "", err
	}
	a.reloadImportedConfig()
	return migrate.LocalJSON(bundle)
}

func parseExportSections(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	var sections []string
	if err := json.Unmarshal([]byte(raw), &sections); err != nil {
		return nil
	}
	return sections
}

func (a *App) reloadImportedConfig() {
	if loaded, err := settings.Load(a.settingsDir()); err == nil {
		a.settings = loaded
		if n := loaded.ChunkStreams(); n > 0 {
			miao.SetChunkStreams(n)
		}
		if autostart.Supported() {
			_ = autostart.SetEnabled(loaded.LaunchAtLogin)
		}
	}
	if a.keys != nil {
		a.applyNet()
	}
}

// SetNetworkSettings persists region / DERP map URL and applies them to the adapter.
// A typed map URL takes over from any scanned relay.
func (a *App) SetNetworkSettings(region string, derpMapURL string) error {
	settings := a.loadNetSettings()
	settings.Region = strings.TrimSpace(region)
	settings.DERPMapURL = strings.TrimSpace(derpMapURL)
	if settings.DERPMapURL != "" {
		settings.DERPMode, settings.DERPRegionID = "", 0
	}
	if err := a.keys.SaveSettings(settings); err != nil {
		return err
	}
	a.applyNet()
	return nil
}

// TailcatVersion reports the compiled github.com/tailscale/tailcat module version.
func (a *App) TailcatVersion() string {
	return adapter.TailcatVersion()
}

// SelectDirectory opens a native folder picker when a window is available.
func (a *App) SelectDirectory(title string) (string, error) {
	if a.ctx == nil {
		return "", fmt.Errorf("directory picker requires a running window")
	}
	return runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{Title: title})
}

// SelectFiles opens a native multi-file picker when a window is available.
func (a *App) SelectFiles(title string) ([]string, error) {
	if a.ctx == nil {
		return nil, fmt.Errorf("file picker requires a running window")
	}
	return runtime.OpenMultipleFilesDialog(a.ctx, runtime.OpenDialogOptions{Title: title})
}

// GetClientInfo returns uptime start time, app version, Tailcat module version, and last update check.
func (a *App) GetClientInfo() ClientInfo {
	info := ClientInfo{
		StartedAt:      a.startedAt.UTC().Format(time.RFC3339),
		AppVersion:     appinfo.ClientVersion(),
		TailcatVersion: appinfo.TailcatVersion(),
	}
	if a.settings != nil {
		_, last := a.settings.Snapshot()
		if !last.IsZero() {
			info.LastUpdateCheck = last.UTC().Format(time.RFC3339)
		}
	}
	return info
}

// RecordUpdateCheck runs a real GitHub release check and returns client info.
// Prefer CheckForUpdate when the caller needs the update card.
func (a *App) RecordUpdateCheck() (ClientInfo, error) {
	if _, err := a.CheckForUpdate(); err != nil {
		return a.GetClientInfo(), err
	}
	return a.GetClientInfo(), nil
}

// GetUpdateStatus returns the persisted update card without contacting GitHub.
// While a zip download is in flight, Status is StatusDownloading and ProgressPercent
// reflects the latest emit even if the Settings page has unmounted.
func (a *App) GetUpdateStatus() UpdateStatus {
	var st settings.UpdateState
	if a.settings != nil {
		st = a.settings.UpdateState()
	}
	status := composeUpdateStatus(st, appinfo.ClientVersion(), goruntime.GOOS)
	return overlayUpdateDownload(status, a.downloadProgress())
}

// CheckForUpdate fetches the newest applicable GitHub Release and stores the result.
// Pre-releases are included only when Receive Beta Updates is on.
func (a *App) CheckForUpdate() (UpdateStatus, error) {
	if prog := a.downloadProgress(); prog.downloading {
		return a.GetUpdateStatus(), nil
	}
	a.updateMu.Lock()
	defer a.updateMu.Unlock()
	if a.settings == nil {
		return UpdateStatus{}, fmt.Errorf("settings store is not available")
	}
	if updateCooling(a.settings.UpdateState(), time.Now()) {
		return composeUpdateStatus(a.settings.UpdateState(), appinfo.ClientVersion(), goruntime.GOOS), nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	result := a.checkerLocked().Check(ctx)
	next := foldUpdateResult(a.settings.UpdateState(), result, time.Now())
	if err := a.settings.SetUpdateState(next); err != nil {
		return composeUpdateStatus(a.settings.UpdateState(), appinfo.ClientVersion(), goruntime.GOOS), err
	}
	status := composeUpdateStatus(a.settings.UpdateState(), appinfo.ClientVersion(), goruntime.GOOS)
	a.emitUpdate(status)
	return status, nil
}

// DownloadUpdate writes the stored release zip into the Downloads folder.
// Progress and StatusDownloading live on App so the download keeps going when
// the Settings page unmounts; returning to Settings rehydrates from GetUpdateStatus.
// updateMu is not held for the HTTP transfer so GetUpdateStatus/CheckForUpdate stay responsive.
func (a *App) DownloadUpdate() (UpdateStatus, error) {
	if prog := a.downloadProgress(); prog.downloading {
		return a.GetUpdateStatus(), nil
	}

	a.updateMu.Lock()
	if a.settings == nil {
		a.updateMu.Unlock()
		return UpdateStatus{}, fmt.Errorf("settings store is not available")
	}
	if prog := a.downloadProgress(); prog.downloading {
		status := composeUpdateStatus(a.settings.UpdateState(), appinfo.ClientVersion(), goruntime.GOOS)
		a.updateMu.Unlock()
		return overlayUpdateDownload(status, prog), nil
	}
	st := a.settings.UpdateState()
	status := composeUpdateStatus(st, appinfo.ClientVersion(), goruntime.GOOS)
	if !status.UpdateAvailable || st.DownloadURL == "" || st.AssetName == "" {
		a.updateMu.Unlock()
		return status, fmt.Errorf("no update to download")
	}
	downloadURL := st.DownloadURL
	assetName := st.AssetName
	checker := a.checkerLocked()
	a.setDownloadProgress(true, 0)
	status.Status = update.StatusDownloading
	status.ProgressPercent = 0
	status.UpdateAvailable = true
	status.Error = ""
	status.DownloadedPath = ""
	a.updateMu.Unlock()
	a.emitUpdate(status)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	path, err := checker.Download(ctx, downloadURL, assetName, func(p update.Progress) {
		a.setDownloadProgress(true, p.Percent)
		a.emitProgress(UpdateProgress{Received: p.Received, Total: p.Total, Percent: p.Percent})
	})

	a.updateMu.Lock()
	defer a.updateMu.Unlock()
	a.setDownloadProgress(false, 0)
	if a.settings == nil {
		return UpdateStatus{}, fmt.Errorf("settings store is not available")
	}
	if err != nil {
		status = composeUpdateStatus(a.settings.UpdateState(), appinfo.ClientVersion(), goruntime.GOOS)
		status.Error = update.ErrDownload
		status.Status = update.StatusAvailable
		status.UpdateAvailable = true
		status.DownloadedPath = ""
		status.ProgressPercent = 0
		a.emitUpdate(status)
		return status, nil
	}
	st = a.settings.UpdateState()
	st.DownloadedPath = path
	st.Status = update.StatusDownloaded
	st.Error = ""
	if err := a.settings.SetUpdateState(st); err != nil {
		return composeUpdateStatus(a.settings.UpdateState(), appinfo.ClientVersion(), goruntime.GOOS), err
	}
	status = composeUpdateStatus(a.settings.UpdateState(), appinfo.ClientVersion(), goruntime.GOOS)
	status.ProgressPercent = 100
	a.emitUpdate(status)
	return status, nil
}

type updateDownloadProgress struct {
	downloading bool
	percent     int
}

func (a *App) downloadProgress() updateDownloadProgress {
	a.updateProgMu.Lock()
	defer a.updateProgMu.Unlock()
	return updateDownloadProgress{downloading: a.updateDownloading, percent: a.updateProgressPct}
}

func (a *App) setDownloadProgress(active bool, percent int) {
	a.updateProgMu.Lock()
	defer a.updateProgMu.Unlock()
	a.updateDownloading = active
	if active {
		if percent < 0 {
			percent = 0
		}
		if percent > 100 {
			percent = 100
		}
		a.updateProgressPct = percent
		return
	}
	a.updateProgressPct = 0
}

func overlayUpdateDownload(status UpdateStatus, prog updateDownloadProgress) UpdateStatus {
	if !prog.downloading {
		return status
	}
	status.Status = update.StatusDownloading
	status.ProgressPercent = prog.percent
	status.UpdateAvailable = true
	status.Error = ""
	status.DownloadedPath = ""
	return status
}

// RevealDownloadedUpdate shows the downloaded zip in Finder or Explorer.
func (a *App) RevealDownloadedUpdate() error {
	status := a.GetUpdateStatus()
	if status.DownloadedPath == "" {
		return fmt.Errorf("no downloaded update")
	}
	if !fileExists(status.DownloadedPath) {
		return fmt.Errorf("downloaded update is missing")
	}
	return update.Reveal(status.DownloadedPath)
}

// RevealPath shows a local file or folder in Finder or Explorer.
// Files are selected (Finder Reveal / Explorer /select); folders are opened.
func (a *App) RevealPath(path string) error {
	path = strings.TrimSpace(path)
	if path == "" {
		return fmt.Errorf("empty path")
	}
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	if _, err := os.Stat(path); err != nil {
		return fmt.Errorf("path not found")
	}
	return update.Reveal(path)
}

// updateGOOS is the release flavor to download. The full Linux package
// updates to the full tarball so it keeps its WebRTC WebKitGTK.
func updateGOOS() string {
	if linuxwebview.Bundled() {
		return update.LinuxFull
	}
	return goruntime.GOOS
}

func (a *App) checkerLocked() *update.Checker {
	includePre := false
	if a.settings != nil {
		includePre = a.settings.BetaUpdatesEnabled()
	}
	if a.updates == nil {
		updateURL := os.Getenv("TAILCAT_UPDATE_URL")
		cfg := update.Config{
			CurrentVersion:    appinfo.ClientVersion(),
			LatestURL:         updateURL,
			DownloadsDir:      os.Getenv("TAILCAT_DOWNLOADS_DIR"),
			GOOS:              updateGOOS(),
			GOARCH:            goruntime.GOARCH,
			UserAgent:         update.UserAgent(appinfo.ClientVersion()),
			IncludePrerelease: includePre,
		}
		// Tests point both feeds at the same httptest server via TAILCAT_UPDATE_URL.
		if updateURL != "" {
			cfg.ReleasesURL = updateURL
		}
		a.updates = update.New(cfg)
	}
	a.updates.SetIncludePrerelease(includePre)
	return a.updates
}

func (a *App) emitUpdate(status UpdateStatus) {
	if a.ctx == nil {
		return
	}
	runtime.EventsEmit(a.ctx, updateEventName, status)
}

func (a *App) emitProgress(progress UpdateProgress) {
	if a.ctx == nil {
		return
	}
	runtime.EventsEmit(a.ctx, updateProgressEventName, progress)
}

func updateCooling(st settings.UpdateState, now time.Time) bool {
	return !st.RetryAt.IsZero() && now.Before(st.RetryAt)
}

func updateSucceeded(st settings.UpdateState) bool {
	switch st.Status {
	case update.StatusUpToDate, update.StatusAvailable, update.StatusDownloaded, update.StatusUnsupported:
		return true
	default:
		return false
	}
}

func foldUpdateResult(prev settings.UpdateState, result update.Result, now time.Time) settings.UpdateState {
	next := prev
	if result.Status == update.StatusError {
		if result.Error == update.ErrRateLimit {
			reset := result.RetryAt
			if !reset.After(now) {
				reset = now.Add(time.Hour)
			}
			next.RetryAt = reset.UTC()
			if !updateSucceeded(prev) {
				next.Status = update.StatusError
				next.Error = result.Error
			}
			return next
		}
		next.CheckedAt = now.UTC()
		if updateSucceeded(prev) {
			return next
		}
		next.Status = update.StatusError
		next.Error = result.Error
		return next
	}
	next.CheckedAt = now.UTC()
	next.RetryAt = time.Time{}
	next.Status = result.Status
	next.Error = result.Error
	next.LatestTag = result.LatestTag
	next.LatestVersion = result.LatestVersion
	next.ReleaseURL = result.ReleaseURL
	next.Notes = result.Notes
	next.AssetName = result.AssetName
	next.DownloadURL = result.DownloadURL
	if result.AssetName == "" || result.AssetName != prev.AssetName {
		next.DownloadedPath = ""
	}
	if next.Status == update.StatusUpToDate || next.Status == update.StatusUnsupported {
		next.DownloadedPath = ""
	}
	if next.Status == update.StatusAvailable && next.DownloadedPath != "" && fileExists(next.DownloadedPath) {
		next.Status = update.StatusDownloaded
	}
	return next
}

func composeUpdateStatus(st settings.UpdateState, current, goos string) UpdateStatus {
	out := UpdateStatus{
		CurrentVersion: current,
		LatestVersion:  st.LatestVersion,
		LatestTag:      st.LatestTag,
		Notes:          st.Notes,
		ReleaseURL:     st.ReleaseURL,
		AssetName:      st.AssetName,
		DownloadURL:    st.DownloadURL,
		DownloadedPath: st.DownloadedPath,
		Status:         st.Status,
		Error:          st.Error,
		Platform:       goos,
	}
	if !st.CheckedAt.IsZero() {
		out.LastChecked = st.CheckedAt.UTC().Format(time.RFC3339)
	}
	switch st.Status {
	case update.StatusAvailable, update.StatusDownloaded:
		newer, err := update.IsNewer(st.LatestVersion, current)
		if err != nil || !newer || st.DownloadURL == "" {
			if err == nil && !newer {
				out.Status = update.StatusUpToDate
				out.DownloadedPath = ""
			}
			return out
		}
		if st.Status == update.StatusDownloaded && !fileExists(st.DownloadedPath) {
			out.Status = update.StatusAvailable
			out.DownloadedPath = ""
		}
		out.UpdateAvailable = true
	}
	return out
}

func fileExists(path string) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && info != nil && !info.IsDir()
}

// GetSystemInfo returns OS version, launch-at-login state, and a local network summary.
func (a *App) GetSystemInfo() SystemInfo {
	return a.systemInfo()
}

// syncLaunchAtLogin stores the OS login item in settings. The installer can
// write that item before settings.json exists, and the toggle reads it back.
func (a *App) syncLaunchAtLogin() {
	if a.settings == nil || !autostart.Supported() {
		return
	}
	enabled, err := autostart.Enabled()
	if err != nil {
		return
	}
	saved, _ := a.settings.Snapshot()
	if saved == enabled {
		return
	}
	_ = a.settings.SetLaunchAtLogin(enabled)
}

// SetLaunchAtLogin updates the persisted preference and, on macOS/Windows, the OS login item.
func (a *App) SetLaunchAtLogin(enabled bool) (SystemInfo, error) {
	if autostart.Supported() {
		if err := autostart.SetEnabled(enabled); err != nil {
			return a.systemInfo(), err
		}
	}
	if a.settings != nil {
		if err := a.settings.SetLaunchAtLogin(enabled); err != nil {
			return a.systemInfo(), err
		}
	}
	return a.systemInfo(), nil
}

// SetReceiveBetaUpdates persists whether check-for-update should consider GitHub pre-releases.
func (a *App) SetReceiveBetaUpdates(enabled bool) (SystemInfo, error) {
	if a.settings != nil {
		if err := a.settings.SetReceiveBetaUpdates(enabled); err != nil {
			return a.systemInfo(), err
		}
	}
	return a.systemInfo(), nil
}

func (a *App) systemInfo() SystemInfo {
	net := sysinfo.Network()
	info := SystemInfo{
		OSVersion:              sysinfo.OSVersion(),
		LaunchAtLoginSupported: autostart.Supported(),
		NetworkOnline:          net.Online,
		NetworkSummary:         net.Summary,
	}
	if a.settings != nil {
		info.LaunchAtLogin, _ = a.settings.Snapshot()
		info.ReceiveBetaUpdates = a.settings.BetaUpdatesEnabled()
	}
	if autostart.Supported() {
		if enabled, err := autostart.Enabled(); err == nil {
			info.LaunchAtLogin = enabled
		}
	}
	return info
}
