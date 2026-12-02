package remote

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/mushroom11s/tailcat-box/internal/adapter"
	"github.com/mushroom11s/tailcat-box/internal/chat"
	"github.com/mushroom11s/tailcat-box/internal/deskcap"
	"github.com/mushroom11s/tailcat-box/internal/hostbar"
	"github.com/mushroom11s/tailcat-box/internal/sas"
	"github.com/mushroom11s/tailcat-box/internal/session"
	"github.com/mushroom11s/tailcat-box/internal/sysinfo"
)

const portRemote = 104

// View is the session the UI renders.
type View struct {
	Role     string `json:"role"`
	State    string `json:"state"`
	Address  string `json:"address,omitempty"`
	Peer     string `json:"peer,omitempty"`
	Mode     string `json:"mode,omitempty"`
	Error    string `json:"error,omitempty"`
	PeerPath string `json:"peerPath,omitempty"`
	PeerOS   string `json:"peerOS,omitempty"`
	Token    string `json:"token,omitempty"`
	Code     string `json:"code,omitempty"`
	Forever  bool   `json:"forever,omitempty"`
}

// Service is one remote-control session. The host shares a screen. The guest
// watches it and, once the host has allowed the peer, sends keyboard and mouse.
type Service struct {
	ad     adapter.ChatAdapter
	net    adapter.NetworkOpts
	mu     sync.Mutex
	inject Injector
	side   *side
	events chan adapter.Event
	// urgent is progress that still has to reach the window after picture
	// frames have filled the event queue.
	urgent []adapter.Event
	// picture is the newest JPEG waiting for the guest window.
	// pictureHot means a flusher is already delivering it, so a newer
	// frame replaces the payload instead of lining up behind it.
	picture    string
	pictureHot bool
	// video and cursor are coalesced on their own, so a pointer move
	// does not replace a picture that is still being handed to the window.
	video     string
	videoHot  bool
	cursor    string
	cursorHot bool
	// lastPaste is the controlling computer's clipboard already delivered.
	// The same text again is a normal Ctrl+V, so a copy made on the
	// controlled computer can still be pasted there.
	lastPaste   string
	lastFiles   string
	clipSending bool
	ownText     string
	ownFiles    string
	suppressVUp bool
	clipMu      sync.Mutex
	clipFiles   map[string]*clipFileIn
	clipBatches map[string]*clipBatch
}

// frameGrab is the live desktop. Tests replace it so a host session
// does not open the real screen.
var frameGrab = deskcap.MotionPicture

type side struct {
	role    string
	state   string
	addr    string
	peer    string
	mode    string
	err     string
	token   string
	code    string
	forever bool
	path    string
	peerOS  string
	pathGen int
	// attempt marks this visit. A frame from the previous visit is ignored.
	attempt   string
	room      adapter.Room
	ctx       context.Context
	cancel    context.CancelFunc
	ready     chan string
	frameBusy bool
	// pendingFrame is the newest picture that arrived while one was
	// already on the wire. Older ones are discarded.
	pendingFrame  []byte
	videoBusy     bool
	pendingVideo  *videoPacket
	cursorBusy    bool
	pendingCursor *cursorPacket
	// deskRun means the capture loop is alive for this host session.
	deskRun  bool
	pingBusy bool
	// inputBusy is a mouse move already on the wire. A newer move replaces
	// pendingMove instead of waiting behind the one that is still sending.
	inputBusy   bool
	pendingMove *Input
	// accepted means this visit was allowed. A trusted computer allows at
	// once, before the path back to it can carry the answer, so a later
	// hello from the same visit is answered again.
	accepted   bool
	allowBusy  bool
	allowFails int
	// picture is the guest's capture choice. Empty follows the link.
	picture string
	// fps is the guest's frame-rate choice. Zero keeps the adaptive pace.
	fps int
	// lastSeen is the last sign that the other computer is still there.
	lastSeen time.Time
}

func New(ad adapter.ChatAdapter) *Service {
	return &Service{ad: ad, events: make(chan adapter.Event, 32)}
}

func (s *Service) Events() <-chan adapter.Event { return s.events }

func (s *Service) SetNetwork(net adapter.NetworkOpts) {
	s.mu.Lock()
	s.net = net
	s.mu.Unlock()
}

func (s *Service) SetInjector(in Injector) {
	s.mu.Lock()
	s.inject = in
	s.mu.Unlock()
}

func (s *Service) StartHost(keyJSON, token string, forever bool) (View, error) {
	s.finish("")
	token = strings.TrimSpace(token)
	if token == "" {
		var err error
		token, err = randomToken()
		if err != nil {
			return View{}, err
		}
	}
	room, ctx, cancel, err := s.listen(keyJSON)
	if err != nil {
		return View{}, err
	}
	current := &side{role: "host", state: "listening", token: token, forever: forever, room: room, ctx: ctx, cancel: cancel, ready: make(chan string, 1)}
	s.mu.Lock()
	s.side = current
	s.mu.Unlock()
	go s.readLoop(current)
	addr, err := waitAddr(current.ready)
	if err != nil {
		s.finish(err.Error())
		return View{}, err
	}
	s.mu.Lock()
	if s.side == current {
		current.addr = addr
		current.code = EncodeCode(addr, current.token)
	}
	hosting := s.side == current
	view := s.viewLocked()
	s.mu.Unlock()
	s.publish(view)
	if hosting {
		s.startDesk(current)
	}
	return view, nil
}

// hangupGuest tells the host this visit is over before a new dial replaces it.
// One short try: the other computer may already be gone, and Connect must not wait out the normal send retries.
func (s *Service) hangupGuest() {
	s.mu.Lock()
	current := s.side
	if current == nil || current.role != "guest" || current.peer == "" || current.attempt == "" || current.room == nil {
		s.mu.Unlock()
		return
	}
	room := current.room
	peer := current.peer
	attempt := current.attempt
	s.mu.Unlock()
	frame, err := chat.Pack(map[string]any{"type": "remote-end", "attempt": attempt}, nil)
	if err != nil {
		return
	}
	sender, ok := room.(adapter.PeerSender)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 1200*time.Millisecond)
	_ = sender.SendEnvelopeTo(ctx, peer, portRemote, frame)
	cancel()
}

func (s *Service) Connect(raw, mode, keyJSON string) (View, error) {
	address, token, ok := ParseCode(raw)
	if !ok {
		address = strings.TrimSpace(raw)
		token = ""
	}
	if !strings.HasPrefix(address, "tc") {
		return View{}, fmt.Errorf("That is not a Tailcat address.")
	}
	mode = normalizeMode(mode)
	s.hangupGuest()
	s.finish("")
	room, ctx, cancel, err := s.listen(keyJSON)
	if err != nil {
		return View{}, err
	}
	attempt, err := randomToken()
	if err != nil {
		cancel()
		_ = room.Close()
		return View{}, err
	}
	current := &side{role: "guest", state: "waiting", peer: address, mode: mode, attempt: attempt, room: room, ctx: ctx, cancel: cancel, ready: make(chan string, 1)}
	s.mu.Lock()
	s.side = current
	s.mu.Unlock()
	go s.readLoop(current)
	addr, err := waitAddr(current.ready)
	if err != nil {
		s.finish(err.Error())
		return View{}, err
	}
	s.mu.Lock()
	if s.side == current {
		current.addr = addr
	}
	s.mu.Unlock()
	if err := room.SetPeer(address); err != nil {
		s.finish("Could not reach the other computer.")
		return View{}, fmt.Errorf("Could not reach the other computer.")
	}
	s.watchPath(current)
	hello := map[string]any{"type": "remote-hello", "mode": mode, "from": addr, "token": token, "os": sysinfo.OSVersion(), "attempt": attempt}
	if err := s.send(current, hello); err != nil {
		s.finish("Could not reach the other computer.")
		return View{}, fmt.Errorf("Could not reach the other computer.")
	}
	go s.repeatHello(current, hello)
	view := s.snapshot()
	s.publish(view)
	return view, nil
}

// repeatHello keeps asking until the host answers. The first hello can arrive
// before the path back to this computer is ready, which is when a trusted
// host allows immediately and its reply is lost.
func (s *Service) repeatHello(current *side, meta map[string]any) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for n := 0; n < 8; n++ {
		select {
		case <-current.ctx.Done():
			return
		case <-ticker.C:
		}
		s.mu.Lock()
		waiting := s.side == current && current.state == "waiting"
		s.mu.Unlock()
		if !waiting {
			return
		}
		_ = s.sendQuick(current, meta)
	}
	s.mu.Lock()
	still := s.side == current && current.state == "waiting"
	s.mu.Unlock()
	if still {
		s.finishSide(current, "Could not reach the other computer.")
	}
}

func (s *Service) Allow() error {
	s.mu.Lock()
	current := s.side
	if current == nil || current.role != "host" || (current.state != "incoming" && current.state != "live") {
		s.mu.Unlock()
		return fmt.Errorf("There is no request to allow.")
	}
	current.accepted = true
	s.mu.Unlock()
	return s.deliverAllow(current)
}

// deliverAllow tells the guest the screen is open. The visit stays incoming
// until that reply is actually sent, so this computer does not claim it is
// being controlled while the other side is still waiting.
func (s *Service) deliverAllow(current *side) error {
	s.mu.Lock()
	if s.side != current || current == nil || !current.accepted || current.allowBusy {
		s.mu.Unlock()
		return nil
	}
	if current.state != "incoming" && current.state != "live" {
		s.mu.Unlock()
		return fmt.Errorf("There is no request to allow.")
	}
	current.allowBusy = true
	attempt := current.attempt
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		if s.side == current {
			current.allowBusy = false
		}
		s.mu.Unlock()
	}()
	if err := s.sendQuick(current, map[string]any{"type": "remote-allow", "os": sysinfo.OSVersion(), "attempt": attempt}); err != nil {
		s.mu.Lock()
		if s.side == current {
			current.allowFails++
			fails := current.allowFails
			s.mu.Unlock()
			if fails >= 3 {
				s.returnToListen("Could not reach the other computer.")
			}
		} else {
			s.mu.Unlock()
		}
		return fmt.Errorf("Could not reach the other computer.")
	}
	s.mu.Lock()
	if s.side != current {
		s.mu.Unlock()
		return nil
	}
	current.state = "live"
	current.err = ""
	current.allowFails = 0
	current.lastSeen = time.Now()
	view := current.view()
	s.mu.Unlock()
	s.publish(view)
	return nil
}

func (s *Service) Deny() error {
	s.mu.Lock()
	current := s.side
	if current == nil || current.role != "host" || current.state != "incoming" {
		s.mu.Unlock()
		return fmt.Errorf("There is no request to deny.")
	}
	attempt := current.attempt
	peer := current.peer
	s.mu.Unlock()
	if peer != "" {
		_ = s.sendTo(current, peer, map[string]any{"type": "remote-deny", "attempt": attempt})
	}
	s.returnToListen("")
	return nil
}

func (s *Service) End() {
	DisarmKeys()
	s.mu.Lock()
	s.lastPaste = ""
	s.suppressVUp = false
	current := s.side
	if current == nil || s.side != current {
		s.mu.Unlock()
		return
	}
	s.side = nil
	current.state = "ended"
	view := current.view()
	room := current.room
	peer := current.peer
	attempt := current.attempt
	cancel := current.cancel
	s.mu.Unlock()
	s.publish(view)
	notifyRemoteEnd(room, peer, attempt)
	if cancel != nil {
		cancel()
	}
	if room != nil {
		_ = room.Close()
	}
}

// Release drops the computer that is connected. The controlled computer keeps
// the same control code and goes back to waiting for the next one.
func (s *Service) Release() {
	DisarmKeys()
	s.mu.Lock()
	current := s.side
	if current == nil {
		s.mu.Unlock()
		return
	}
	if current.role != "host" {
		s.mu.Unlock()
		s.End()
		return
	}
	room := current.room
	peer := current.peer
	attempt := current.attempt
	s.mu.Unlock()
	notifyRemoteEnd(room, peer, attempt)
	s.returnToListen("")
}

func notifyRemoteEnd(room adapter.Room, peer, attempt string) {
	if room == nil || peer == "" || attempt == "" {
		return
	}
	frame, err := chat.Pack(map[string]any{"type": "remote-end", "attempt": attempt}, nil)
	if err != nil {
		return
	}
	sender, ok := room.(adapter.PeerSender)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 1200*time.Millisecond)
	defer cancel()
	_ = sender.SendEnvelopeTo(ctx, peer, portRemote, frame)
}

func (s *Service) SendSignal(metaJSON string) error {
	var meta map[string]any
	if err := json.Unmarshal([]byte(metaJSON), &meta); err != nil || meta == nil {
		return fmt.Errorf("invalid signal")
	}
	switch meta["type"] {
	case "rtc-offer", "rtc-answer", "rtc-hangup":
	default:
		return fmt.Errorf("invalid signal")
	}
	s.mu.Lock()
	current := s.side
	s.mu.Unlock()
	if current == nil || current.peer == "" {
		return fmt.Errorf("no peer")
	}
	return s.send(current, meta)
}

func (s *Service) SendInput(in Input) error {
	if !validInput(in) {
		return fmt.Errorf("invalid input")
	}
	s.mu.Lock()
	current := s.side
	if current == nil || current.role != "guest" || current.state != "live" {
		s.mu.Unlock()
		return fmt.Errorf("the remote session is not live")
	}
	if in.Kind == "move" {
		if current.inputBusy {
			copied := in
			current.pendingMove = &copied
			s.mu.Unlock()
			return nil
		}
		current.inputBusy = true
		s.mu.Unlock()
		go s.pumpMove(current, in)
		return nil
	}
	s.mu.Unlock()
	return s.sendInput(current, in)
}

// pumpMove sends the latest pointer position. Moves that arrive while one
// is still leaving are collapsed, so the cursor does not replay a queue.
func (s *Service) pumpMove(current *side, in Input) {
	for {
		_ = s.sendInput(current, in)
		s.mu.Lock()
		if s.side != current {
			current.inputBusy = false
			current.pendingMove = nil
			s.mu.Unlock()
			return
		}
		next := current.pendingMove
		current.pendingMove = nil
		if next == nil {
			current.inputBusy = false
			s.mu.Unlock()
			return
		}
		in = *next
		s.mu.Unlock()
	}
}

func (s *Service) sendInput(current *side, in Input) error {
	payload := map[string]any{"type": "remote-input", "kind": in.Kind}
	switch in.Kind {
	case "move":
		payload["x"] = in.X
		payload["y"] = in.Y
	case "down", "up":
		payload["button"] = in.Button
	case "wheel":
		payload["dy"] = in.Dy
	case "key":
		payload["code"] = in.Code
		payload["down"] = in.Down
	}
	if current == nil || current.room == nil || current.peer == "" {
		return fmt.Errorf("no peer")
	}
	return sendOnce(current.room, current.peer, payload)
}

// HandleKey forwards one key. Ctrl+V or Cmd+V pastes text or files copied
// on this computer into the controlled computer when that clipboard is new.
func (s *Service) HandleKey(code string, down, ctrl, alt bool) error {
	if !down && code == "KeyV" {
		s.mu.Lock()
		skip := s.suppressVUp
		s.suppressVUp = false
		s.mu.Unlock()
		if skip {
			return nil
		}
	}
	if down && code == "KeyV" && ctrl && !alt {
		files, ferr := readClipboardFiles()
		if ferr == nil && len(files) > 0 {
			sig := clipSig(files)
			s.mu.Lock()
			same := sig == s.lastFiles
			sending := s.clipSending
			if !same && !sending {
				s.lastFiles = sig
				s.clipSending = true
				s.suppressVUp = true
			}
			s.mu.Unlock()
			if same && !sending {
				return s.SendInput(Input{Kind: "key", Code: code, Down: down})
			}
			if !same && !sending {
				go func() {
					s.sendClipboardFiles(files, true)
					s.mu.Lock()
					s.clipSending = false
					s.mu.Unlock()
				}()
			}
			return nil
		}
		text, err := readClipboardText()
		if err == nil && text != "" {
			if len(text) > 256*1024 {
				text = text[:256*1024]
			}
			s.mu.Lock()
			same := text == s.lastPaste
			if !same {
				s.lastPaste = text
				s.suppressVUp = true
			}
			s.mu.Unlock()
			if !same {
				return s.sendPaste(text, true)
			}
		}
	}
	return s.SendInput(Input{Kind: "key", Code: code, Down: down})
}

func (s *Service) sendPaste(text string, hold bool) error {
	s.mu.Lock()
	current := s.side
	if current == nil || current.role != "guest" || current.state != "live" || current.peer == "" || current.room == nil {
		s.mu.Unlock()
		return fmt.Errorf("the remote session is not live")
	}
	room := current.room
	peer := current.peer
	s.mu.Unlock()
	return sendOnce(room, peer, map[string]any{"type": "remote-paste", "text": text, "hold": hold})
}

// SetPicture asks the controlled computer to capture at a chosen size.
// auto follows the link: direct is 1440p and anything else is 720p.
func (s *Service) SetPicture(id string) error {
	choice, ok := normalizePicture(id)
	if !ok {
		return fmt.Errorf("unknown picture")
	}
	s.mu.Lock()
	current := s.side
	if current == nil || current.role != "guest" || current.state != "live" || current.peer == "" || current.room == nil {
		s.mu.Unlock()
		return fmt.Errorf("the remote session is not live")
	}
	room := current.room
	peer := current.peer
	s.mu.Unlock()
	sent := choice
	if sent == "" {
		sent = "auto"
	}
	return sendOnce(room, peer, map[string]any{"type": "remote-quality", "id": sent})
}

// SetFPS asks the controlled computer to capture at 15, 30, or 60 frames
// per second. auto keeps the pace that follows how fast each frame encodes.
func (s *Service) SetFPS(id string) error {
	fps, ok := normalizeFPS(id)
	if !ok {
		return fmt.Errorf("unknown frame rate")
	}
	s.mu.Lock()
	current := s.side
	if current == nil || current.role != "guest" || current.state != "live" || current.peer == "" || current.room == nil {
		s.mu.Unlock()
		return fmt.Errorf("the remote session is not live")
	}
	room := current.room
	peer := current.peer
	s.mu.Unlock()
	sent := id
	if sent == "" || fps == 0 {
		sent = "auto"
	}
	return sendOnce(room, peer, map[string]any{"type": "remote-fps", "fps": sent})
}

// SetPointer asks the controlled computer which cursor to draw into the picture.
// smart leaves the ordinary arrow out. remote always draws it. local draws none.
func (s *Service) SetPointer(mode string) error {
	switch mode {
	case "smart", "remote", "local":
	default:
		return fmt.Errorf("unknown pointer")
	}
	s.mu.Lock()
	current := s.side
	if current == nil || current.role != "guest" || current.state != "live" || current.peer == "" || current.room == nil {
		s.mu.Unlock()
		return fmt.Errorf("the remote session is not live")
	}
	room := current.room
	peer := current.peer
	s.mu.Unlock()
	return sendOnce(room, peer, map[string]any{"type": "remote-pointer", "mode": mode})
}

func normalizeFPS(id string) (int, bool) {
	switch strings.TrimSpace(id) {
	case "", "auto":
		return 0, true
	case "15":
		return 15, true
	case "30":
		return 30, true
	case "60":
		return 60, true
	default:
		return 0, false
	}
}

func normalizePicture(id string) (string, bool) {
	switch id {
	case "", "auto":
		return "", true
	case "540p", "720p", "1080p", "1440p":
		return id, true
	default:
		return "", false
	}
}

func pictureSize(id, path string) (int, int) {
	switch id {
	case "540p":
		return 960, 540
	case "720p":
		return 1280, 720
	case "1080p":
		return 1920, 1080
	case "1440p":
		return 2560, 1440
	}
	if path == adapter.PathDirect {
		return 2560, 1440
	}
	return 1280, 720
}

// SendFrame delivers one desktop JPEG to the computer that is watching.
// A frame already on the way is replaced by this one, so the picture never
// queues ahead of the mouse.
func (s *Service) SendFrame(jpeg string) {
	jpeg = strings.TrimSpace(jpeg)
	if jpeg == "" || len(jpeg) > 1_500_000 {
		return
	}
	raw, err := base64.StdEncoding.DecodeString(jpeg)
	if err != nil || len(raw) == 0 {
		return
	}
	s.enqueueFrame(raw)
}

func (s *Service) enqueueFrame(raw []byte) {
	if len(raw) == 0 || len(raw) > 800_000 {
		return
	}
	s.mu.Lock()
	current := s.side
	if current == nil || current.role != "host" || current.state != "live" || current.peer == "" || current.room == nil {
		s.mu.Unlock()
		return
	}
	copied := make([]byte, len(raw))
	copy(copied, raw)
	if current.frameBusy {
		current.pendingFrame = copied
		s.mu.Unlock()
		return
	}
	current.frameBusy = true
	peer := current.peer
	room := current.room
	s.mu.Unlock()
	go s.writeFrames(current, room, peer, copied)
}

func (s *Service) writeFrames(current *side, room adapter.Room, peer string, raw []byte) {
	for {
		s.emitFrame(room, peer, raw)
		s.mu.Lock()
		if s.side != current || current.state != "live" || current.peer == "" || current.room == nil {
			current.frameBusy = false
			current.pendingFrame = nil
			s.mu.Unlock()
			return
		}
		next := current.pendingFrame
		current.pendingFrame = nil
		if next == nil {
			current.frameBusy = false
			s.mu.Unlock()
			return
		}
		raw = next
		peer = current.peer
		room = current.room
		s.mu.Unlock()
	}
}

func (s *Service) emitFrame(room adapter.Room, peer string, raw []byte) {
	payload := base64.StdEncoding.EncodeToString(raw)
	frame, err := chat.Pack(map[string]any{"type": "remote-frame", "jpeg": payload}, nil)
	if err != nil {
		return
	}
	sendRemote(room, peer, frame)
}

type videoPacket struct {
	key  bool
	w    int
	h    int
	name string
	desc []byte
	data []byte
}

type cursorPacket struct {
	x       float64
	y       float64
	visible bool
	showing bool
	arrow   bool
	w       int
	h       int
	hx      int
	hy      int
	png     []byte
}

func (s *Service) enqueueVideo(pic deskcap.Picture) {
	if len(pic.Data) == 0 || len(pic.Data) > 1_500_000 {
		return
	}
	pkt := &videoPacket{
		key: pic.Key, w: pic.W, h: pic.H, name: pic.Name,
		data: append([]byte(nil), pic.Data...),
	}
	if pic.Key && len(pic.Desc) > 0 {
		pkt.desc = append([]byte(nil), pic.Desc...)
	}
	s.mu.Lock()
	current := s.side
	if current == nil || current.role != "host" || current.state != "live" || current.peer == "" || current.room == nil {
		s.mu.Unlock()
		return
	}
	if current.videoBusy {
		current.pendingVideo = pkt
		s.mu.Unlock()
		return
	}
	current.videoBusy = true
	peer := current.peer
	room := current.room
	s.mu.Unlock()
	go s.writeVideo(current, room, peer, pkt)
}

func (s *Service) writeVideo(current *side, room adapter.Room, peer string, pkt *videoPacket) {
	for {
		s.emitVideo(room, peer, pkt)
		s.mu.Lock()
		if s.side != current || current.state != "live" || current.peer == "" || current.room == nil {
			current.videoBusy = false
			current.pendingVideo = nil
			s.mu.Unlock()
			return
		}
		next := current.pendingVideo
		current.pendingVideo = nil
		if next == nil {
			current.videoBusy = false
			s.mu.Unlock()
			return
		}
		pkt = next
		peer = current.peer
		room = current.room
		s.mu.Unlock()
	}
}

func (s *Service) emitVideo(room adapter.Room, peer string, pkt *videoPacket) {
	meta := map[string]any{
		"type": "remote-video",
		"key":  pkt.key,
		"w":    pkt.w,
		"h":    pkt.h,
	}
	if pkt.name != "" {
		meta["codec"] = pkt.name
	}
	if len(pkt.desc) > 0 {
		meta["desc"] = base64.StdEncoding.EncodeToString(pkt.desc)
	}
	frame, err := chat.Pack(meta, pkt.data)
	if err != nil {
		return
	}
	sendRemote(room, peer, frame)
}

func (s *Service) enqueueCursor(pic deskcap.Picture) {
	pkt := &cursorPacket{
		x: pic.CursorX, y: pic.CursorY, visible: pic.CursorVisible,
		showing: pic.CursorShowing, arrow: pic.CursorArrow,
		w: pic.CursorW, h: pic.CursorH, hx: pic.CursorHotX, hy: pic.CursorHotY,
	}
	if len(pic.CursorPNG) > 0 && len(pic.CursorPNG) <= 256_000 {
		pkt.png = append([]byte(nil), pic.CursorPNG...)
	}
	s.mu.Lock()
	current := s.side
	if current == nil || current.role != "host" || current.state != "live" || current.peer == "" || current.room == nil {
		s.mu.Unlock()
		return
	}
	if current.cursorBusy {
		current.pendingCursor = pkt
		s.mu.Unlock()
		return
	}
	current.cursorBusy = true
	peer := current.peer
	room := current.room
	s.mu.Unlock()
	go s.writeCursor(current, room, peer, pkt)
}

func (s *Service) writeCursor(current *side, room adapter.Room, peer string, pkt *cursorPacket) {
	for {
		s.emitCursor(room, peer, pkt)
		s.mu.Lock()
		if s.side != current || current.state != "live" || current.peer == "" || current.room == nil {
			current.cursorBusy = false
			current.pendingCursor = nil
			s.mu.Unlock()
			return
		}
		next := current.pendingCursor
		current.pendingCursor = nil
		if next == nil {
			current.cursorBusy = false
			s.mu.Unlock()
			return
		}
		pkt = next
		peer = current.peer
		room = current.room
		s.mu.Unlock()
	}
}

func (s *Service) emitCursor(room adapter.Room, peer string, pkt *cursorPacket) {
	meta := map[string]any{
		"type":    "remote-cursor",
		"x":       pkt.x,
		"y":       pkt.y,
		"visible": pkt.visible,
		"showing": pkt.showing,
		"arrow":   pkt.arrow,
		"w":       pkt.w,
		"h":       pkt.h,
		"hx":      pkt.hx,
		"hy":      pkt.hy,
	}
	frame, err := chat.Pack(meta, pkt.png)
	if err != nil {
		return
	}
	sendRemote(room, peer, frame)
}

func sendRemote(room adapter.Room, peer string, frame []byte) {
	sender, ok := room.(adapter.PeerSender)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	_ = sender.SendEnvelopeTo(ctx, peer, portRemote, frame)
	cancel()
}

func (s *Service) startDesk(current *side) {
	s.mu.Lock()
	if current == nil || current.deskRun || current.role != "host" || current.ctx == nil {
		s.mu.Unlock()
		return
	}
	current.deskRun = true
	s.mu.Unlock()
	go s.deskLoop(current)
}

func (s *Service) deskLoop(current *side) {
	defer func() {
		s.mu.Lock()
		if s.side == current {
			current.deskRun = false
		}
		s.mu.Unlock()
	}()
	timer := time.NewTimer(time.Millisecond)
	defer timer.Stop()
	wasLive := false
	var barGen int
	defer func() {
		if barGen != 0 {
			hostbar.Hide(barGen)
		}
	}()
	for {
		select {
		case <-current.ctx.Done():
			return
		case <-timer.C:
		}
		s.mu.Lock()
		if s.side != current {
			s.mu.Unlock()
			return
		}
		live := current.role == "host" && current.state == "live" && current.peer != "" && current.room != nil
		path := current.path
		picture := current.picture
		rate := current.fps
		seen := current.lastSeen
		s.mu.Unlock()
		if live && !seen.IsZero() && time.Since(seen) > 8*time.Second {
			s.Release()
			live = false
		}
		wait := 50 * time.Millisecond
		if live {
			if !wasLive {
				deskcap.ResetMotion()
				barGen = hostbar.Show(func() { s.Release() })
				go s.watchHostClipboard(current)
			}
			w, h := pictureSize(picture, path)
			started := time.Now()
			pic, err := frameGrab(w, h)
			if err == nil && len(pic.Data) > 0 {
				if pic.Codec == "h264" {
					s.enqueueVideo(pic)
				} else {
					s.enqueueFrame(pic.Data)
				}
			}
			if err == nil && pic.CursorOn {
				s.enqueueCursor(pic)
			}
			wait = paceWait(time.Since(started), rate)
		} else if wasLive {
			deskcap.Release()
			if barGen != 0 {
				hostbar.Hide(barGen)
				barGen = 0
			}
		}
		wasLive = live
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		timer.Reset(wait)
	}
}

// paceWait is the pause after a grab. Auto runs at 60 fps when the encode is
// fast and near 30 fps when it is not. A chosen rate keeps that period.
func paceWait(elapsed time.Duration, fps int) time.Duration {
	target := 33 * time.Millisecond
	switch fps {
	case 15:
		target = 66 * time.Millisecond
	case 30:
		target = 33 * time.Millisecond
	case 60:
		target = 16 * time.Millisecond
	default:
		if elapsed < 12*time.Millisecond {
			target = 16 * time.Millisecond
		}
	}
	wait := target - elapsed
	if wait < time.Millisecond {
		return time.Millisecond
	}
	return wait
}

// SendSAS asks the controlled Windows computer to open the secure attention screen.
func (s *Service) SendSAS() {
	s.mu.Lock()
	current := s.side
	if current == nil || current.role != "guest" || current.state != "live" || current.peer == "" || current.room == nil {
		s.mu.Unlock()
		return
	}
	room := current.room
	peer := current.peer
	s.mu.Unlock()
	go func() {
		_ = sendOnce(room, peer, map[string]any{"type": "remote-sas"})
	}()
}

// SendPing asks the host to echo an id. The guest uses the round trip as the
// latency shown on the status light. A ping already on the way is dropped.
func (s *Service) SendPing(id string) {
	id = strings.TrimSpace(id)
	if id == "" || len(id) > 64 {
		return
	}
	s.mu.Lock()
	current := s.side
	if current == nil || current.role != "guest" || current.state != "live" || current.peer == "" || current.room == nil || current.pingBusy {
		s.mu.Unlock()
		return
	}
	current.pingBusy = true
	peer := current.peer
	room := current.room
	s.mu.Unlock()
	go func() {
		defer func() {
			s.mu.Lock()
			if s.side == current {
				current.pingBusy = false
			}
			s.mu.Unlock()
		}()
		_ = sendOnce(room, peer, map[string]any{"type": "remote-ping", "id": id})
	}()
}

func (s *Service) listen(keyJSON string) (adapter.Room, context.Context, context.CancelFunc, error) {
	if s.ad == nil {
		return nil, nil, nil, fmt.Errorf("remote control is not available")
	}
	keyer, ok := s.ad.(interface{ GeneratePrivateKeyJSON() (string, error) })
	if !ok {
		return nil, nil, nil, fmt.Errorf("remote control is not available")
	}
	key := strings.TrimSpace(keyJSON)
	if key == "" {
		var err error
		key, err = keyer.GeneratePrivateKeyJSON()
		if err != nil || strings.TrimSpace(key) == "" {
			return nil, nil, nil, fmt.Errorf("remote control is not available")
		}
	}
	sess := session.New(session.KindExec)
	ctx, cancel := context.WithCancel(context.Background())
	s.mu.Lock()
	net := s.net
	s.mu.Unlock()
	room, err := s.ad.StartRoom(ctx, adapter.RoomOpts{
		SessionID:      sess.ID,
		PrivateKeyJSON: key,
		Region:         net.Region,
		DERPMapURL:     net.DERPMapURL,
	})
	if err != nil {
		cancel()
		return nil, nil, nil, err
	}
	return room, ctx, cancel, nil
}

func (s *Service) watchPath(current *side) {
	s.mu.Lock()
	if s.side != current || current.room == nil || current.peer == "" || current.ctx == nil {
		s.mu.Unlock()
		return
	}
	current.pathGen++
	gen := current.pathGen
	room := current.room
	peer := current.peer
	ctx := current.ctx
	s.mu.Unlock()
	updates := room.WatchPeerPath(ctx, peer)
	go func() {
		for path := range updates {
			s.notePath(current, gen, path.Kind)
		}
	}()
}

func (s *Service) notePath(current *side, gen int, kind string) {
	if kind != adapter.PathChecking && kind != adapter.PathDirect && kind != adapter.PathDERP {
		return
	}
	s.mu.Lock()
	if s.side != current || current.pathGen != gen || current.path == kind {
		s.mu.Unlock()
		return
	}
	current.path = kind
	view := current.view()
	s.mu.Unlock()
	s.publish(view)
}

func (s *Service) readLoop(current *side) {
	room := current.room
	if room == nil {
		return
	}
	for ev := range room.Events() {
		s.mu.Lock()
		alive := s.side == current
		s.mu.Unlock()
		if !alive {
			return
		}
		switch ev.Kind {
		case adapter.ChatEventReady:
			if ev.Address != "" {
				select {
				case current.ready <- ev.Address:
				default:
				}
			}
		case adapter.ChatEventInbound:
			if ev.Port != portRemote || len(ev.Data) == 0 {
				continue
			}
			s.onFrame(current, ev.Data)
		case adapter.ChatEventClosed:
			s.finish("The remote session has ended.")
			return
		}
	}
}

func (s *Service) onFrame(current *side, frame []byte) {
	s.mu.Lock()
	if s.side != current {
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()
	meta, payload, err := chat.Unpack(frame)
	if err != nil {
		return
	}
	kind, _ := meta["type"].(string)
	switch kind {
	case "remote-hello":
		if current.role != "host" {
			return
		}
		from, _ := meta["from"].(string)
		from = strings.TrimSpace(from)
		if !strings.HasPrefix(from, "tc") {
			return
		}
		gotToken, _ := meta["token"].(string)
		gotAttempt, _ := meta["attempt"].(string)
		s.mu.Lock()
		expect := ""
		if s.side == current {
			expect = current.token
		}
		s.mu.Unlock()
		if expect != "" && gotToken != expect {
			// Answer that guest only. Do not point the live visit at them.
			_ = s.sendTo(current, from, map[string]any{"type": "remote-deny", "attempt": gotAttempt})
			return
		}
		mode := normalizeMode(fmt.Sprint(meta["mode"]))
		s.mu.Lock()
		if s.side != current || (current.state != "listening" && current.state != "incoming" && current.state != "live") {
			s.mu.Unlock()
			return
		}
		oldPeer := current.peer
		oldAttempt := current.attempt
		if current.accepted && from == current.peer && gotAttempt == current.attempt && (current.state == "incoming" || current.state == "live") {
			live := current.state == "live"
			busy := current.allowBusy
			s.mu.Unlock()
			if !live && !busy {
				go func() { _ = s.deliverAllow(current) }()
			}
			return
		}
		current.accepted = false
		current.allowFails = 0
		current.peer = from
		current.attempt = gotAttempt
		current.mode = mode
		current.state = "incoming"
		current.err = ""
		current.path = ""
		if os, ok := meta["os"].(string); ok {
			current.peerOS = strings.TrimSpace(os)
		}
		room := current.room
		s.mu.Unlock()
		if oldPeer != "" && oldPeer != from {
			_ = s.sendTo(current, oldPeer, map[string]any{"type": "remote-end", "attempt": oldAttempt})
		}
		if room != nil {
			_ = room.SetPeer(from)
		}
		s.watchPath(current)
		s.publish(s.snapshot())
	case "remote-allow":
		if current.role != "guest" || !s.sameAttempt(current, meta) {
			return
		}
		s.mu.Lock()
		if s.side != current || current.state != "waiting" {
			s.mu.Unlock()
			return
		}
		current.state = "live"
		current.lastSeen = time.Now()
		if os, ok := meta["os"].(string); ok {
			current.peerOS = strings.TrimSpace(os)
		}
		view := current.view()
		s.mu.Unlock()
		s.publish(view)
	case "remote-deny":
		if !s.sameAttempt(current, meta) {
			return
		}
		s.finishSide(current, "The other computer declined.")
	case "remote-end":
		if !s.sameAttempt(current, meta) {
			return
		}
		s.mu.Lock()
		hosting := s.side == current && current.role == "host"
		s.mu.Unlock()
		if hosting {
			s.returnToListen("")
			return
		}
		s.finishSide(current, "")
	case "remote-input":
		s.applyRemote(current, meta)
	case "remote-paste":
		s.applyPaste(current, meta)
	case "remote-quality":
		s.applyPicture(current, meta)
	case "remote-fps":
		s.applyFPS(current, meta)
	case "remote-pointer":
		s.applyPointer(current, meta)
	case "remote-clip":
		s.applyClip(current, meta)
	case "remote-clip-file":
		if current.state == "live" {
			s.takeClipFile(current, meta, payload)
		}
	case "remote-sas":
		if current.role == "host" && current.state == "live" {
			go sas.Trigger()
		}
	case "remote-ping":
		if current.role != "host" || current.state != "live" {
			return
		}
		id, _ := meta["id"].(string)
		id = strings.TrimSpace(id)
		if id == "" || len(id) > 64 || current.room == nil || current.peer == "" {
			return
		}
		s.markSeen(current)
		room := current.room
		peer := current.peer
		go func() {
			_ = sendOnce(room, peer, map[string]any{"type": "remote-pong", "id": id})
		}()
	case "remote-pong":
		if current.role != "guest" || current.state != "live" {
			return
		}
		id, _ := meta["id"].(string)
		id = strings.TrimSpace(id)
		if id == "" {
			return
		}
		s.emit(adapter.Event{SessionID: "remote", Kind: "remote-pong", Data: id})
	case "remote-frame":
		if current.role != "guest" || current.state != "live" {
			return
		}
		jpeg, _ := meta["jpeg"].(string)
		if jpeg == "" {
			return
		}
		s.emitPicture(current, jpeg)
	case "remote-video":
		if current.role != "guest" || current.state != "live" || len(payload) == 0 {
			return
		}
		body, err := videoEventJSON(meta, payload)
		if err != nil {
			return
		}
		s.emitCoalesced(current, &s.video, &s.videoHot, "remote-video", body)
	case "remote-cursor":
		if current.role != "guest" || current.state != "live" {
			return
		}
		body, err := cursorEventJSON(meta, payload)
		if err != nil {
			return
		}
		s.emitCoalesced(current, &s.cursor, &s.cursorHot, "remote-cursor", body)
	case "rtc-offer", "rtc-answer", "rtc-hangup":
		raw, ok := chat.RawMeta(frame)
		if ok {
			s.emit(adapter.Event{SessionID: "remote", Kind: "remote-signal", Data: string(raw)})
		}
	}
}

func (s *Service) applyPaste(current *side, meta map[string]any) {
	text, _ := meta["text"].(string)
	if text == "" || len(text) > 256*1024 {
		return
	}
	hold, _ := meta["hold"].(bool)
	s.mu.Lock()
	if s.side != current || current.role != "host" || current.state != "live" {
		s.mu.Unlock()
		return
	}
	inject := s.inject
	if inject == nil {
		inject = openInjector()
		s.inject = inject
	}
	s.mu.Unlock()
	s.mu.Lock()
	s.ownText = text
	s.mu.Unlock()
	if err := writeClipboardText(text); err != nil {
		return
	}
	pressPaste(inject, hold)
}

func (s *Service) applyPointer(current *side, meta map[string]any) {
	if current.role != "host" || current.state != "live" {
		return
	}
	mode, _ := meta["mode"].(string)
	switch mode {
	case "smart", "remote", "local":
		deskcap.SetPointerMode(mode)
	}
}

func (s *Service) applyFPS(current *side, meta map[string]any) {
	if current.role != "host" || current.state != "live" {
		return
	}
	raw, _ := meta["fps"].(string)
	fps, ok := normalizeFPS(raw)
	if !ok {
		return
	}
	s.mu.Lock()
	if s.side == current {
		current.fps = fps
	}
	s.mu.Unlock()
}

func (s *Service) applyPicture(current *side, meta map[string]any) {
	if current.role != "host" || current.state != "live" {
		return
	}
	id, _ := meta["id"].(string)
	choice, ok := normalizePicture(id)
	if !ok {
		return
	}
	s.mu.Lock()
	if s.side == current {
		current.picture = choice
	}
	s.mu.Unlock()
}

func (s *Service) applyClip(current *side, meta map[string]any) {
	if current.role != "guest" || current.state != "live" {
		return
	}
	text, _ := meta["text"].(string)
	if text == "" || len(text) > 256*1024 {
		return
	}
	s.mu.Lock()
	s.lastPaste = text
	s.ownText = text
	s.mu.Unlock()
	_ = writeClipboardText(text)
}

func (s *Service) applyRemote(current *side, meta map[string]any) {
	s.mu.Lock()
	if s.side != current || current.role != "host" || current.state != "live" {
		s.mu.Unlock()
		return
	}
	inject := s.inject
	if inject == nil {
		inject = openInjector()
		s.inject = inject
	}
	s.mu.Unlock()
	in := inputFromMeta(meta)
	if !validInput(in) {
		return
	}
	var err error
	switch in.Kind {
	case "move":
		err = inject.Move(in.X, in.Y)
	case "down":
		err = inject.Button(in.Button, true)
	case "up":
		err = inject.Button(in.Button, false)
	case "wheel":
		err = inject.Wheel(in.Dy)
	case "key":
		err = inject.Key(in.Code, in.Down)
	}
	if err != nil {
		s.mu.Lock()
		if s.side == current && current.err == "" {
			current.err = ErrInput.Error()
			view := current.view()
			s.mu.Unlock()
			s.publish(view)
			return
		}
		s.mu.Unlock()
	}
}

func inputFromMeta(meta map[string]any) Input {
	in := Input{Kind: fmt.Sprint(meta["kind"])}
	if x, ok := meta["x"].(float64); ok {
		in.X = x
	}
	if y, ok := meta["y"].(float64); ok {
		in.Y = y
	}
	if button, ok := meta["button"].(string); ok {
		in.Button = button
	}
	switch dy := meta["dy"].(type) {
	case float64:
		in.Dy = int(dy)
	case int:
		in.Dy = dy
	}
	if code, ok := meta["code"].(string); ok {
		in.Code = code
	}
	if down, ok := meta["down"].(bool); ok {
		in.Down = down
	}
	return in
}

func (s *Service) send(current *side, meta map[string]any) error {
	if current == nil || current.room == nil {
		return fmt.Errorf("no peer")
	}
	peer := current.peer
	if peer == "" {
		if meta["type"] != "remote-hello" {
			return fmt.Errorf("no peer")
		}
		s.mu.Lock()
		peer = current.peer
		s.mu.Unlock()
	}
	return s.sendTo(current, peer, meta)
}

func (s *Service) sendTo(current *side, peer string, meta map[string]any) error {
	if current == nil || current.room == nil || peer == "" {
		return fmt.Errorf("no peer")
	}
	frame, err := chat.Pack(meta, nil)
	if err != nil {
		return err
	}
	sender, ok := current.room.(adapter.PeerSender)
	if !ok {
		return fmt.Errorf("no peer")
	}
	var last error
	for attempt := 0; attempt < 6; attempt++ {
		if attempt > 0 {
			time.Sleep(time.Duration(attempt) * 400 * time.Millisecond)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		last = sender.SendEnvelopeTo(ctx, peer, portRemote, frame)
		cancel()
		if last == nil {
			return nil
		}
	}
	return last
}

// sendQuick is the reply path for allow and a repeated hello. A failed dial
// must be retried on a fresh client instead of waiting out one long timeout.
func (s *Service) sendQuick(current *side, meta map[string]any) error {
	if current == nil || current.room == nil || current.peer == "" {
		return fmt.Errorf("no peer")
	}
	frame, err := chat.Pack(meta, nil)
	if err != nil {
		return err
	}
	sender, ok := current.room.(adapter.PeerSender)
	if !ok {
		return fmt.Errorf("no peer")
	}
	peer := current.peer
	var last error
	for attempt := 0; attempt < 4; attempt++ {
		if attempt > 0 {
			time.Sleep(300 * time.Millisecond)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		last = sender.SendEnvelopeTo(ctx, peer, portRemote, frame)
		cancel()
		if last == nil {
			return nil
		}
	}
	return last
}

func sendOnce(room adapter.Room, peer string, meta map[string]any) error {
	if room == nil || peer == "" {
		return fmt.Errorf("no peer")
	}
	frame, err := chat.Pack(meta, nil)
	if err != nil {
		return err
	}
	sender, ok := room.(adapter.PeerSender)
	if !ok {
		return fmt.Errorf("no peer")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 800*time.Millisecond)
	defer cancel()
	return sender.SendEnvelopeTo(ctx, peer, portRemote, frame)
}

// returnToListen drops the current guest and keeps the host code listening.
// A failed or finished visit must not turn the control code off.
func (s *Service) returnToListen(errText string) {
	s.mu.Lock()
	current := s.side
	if current == nil || current.role != "host" || current.room == nil {
		s.mu.Unlock()
		if current != nil && current.role != "host" {
			s.finish(errText)
		}
		return
	}
	current.state = "listening"
	current.peer = ""
	current.attempt = ""
	current.path = ""
	current.peerOS = ""
	current.mode = ""
	current.err = errText
	current.accepted = false
	current.allowBusy = false
	current.allowFails = 0
	current.pathGen++
	room := current.room
	view := current.view()
	s.mu.Unlock()
	_ = room.SetPeer("")
	s.publish(view)
}

func (s *Service) markSeen(current *side) {
	s.mu.Lock()
	if s.side == current {
		current.lastSeen = time.Now()
	}
	s.mu.Unlock()
}

func (s *Service) sameAttempt(current *side, meta map[string]any) bool {
	got, _ := meta["attempt"].(string)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.side != current || current.attempt == "" || got == "" {
		return false
	}
	return got == current.attempt
}

func (s *Service) finish(errText string) {
	s.mu.Lock()
	current := s.side
	s.mu.Unlock()
	s.finishSide(current, errText)
}

func (s *Service) finishSide(current *side, errText string) {
	DisarmKeys()
	if current == nil {
		return
	}
	s.mu.Lock()
	s.lastPaste = ""
	s.suppressVUp = false
	if s.side != current {
		s.mu.Unlock()
		return
	}
	s.side = nil
	current.state = "ended"
	if errText != "" {
		current.err = errText
	}
	view := current.view()
	cancel := current.cancel
	room := current.room
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if room != nil {
		_ = room.Close()
	}
	s.publish(view)
}

func (s *Service) Current() View {
	return s.snapshot()
}

func (s *Service) snapshot() View {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.viewLocked()
}

func (s *Service) viewLocked() View {
	if s.side == nil {
		return View{State: "idle"}
	}
	return s.side.view()
}

func (c *side) view() View {
	return View{Role: c.role, State: c.state, Address: c.addr, Peer: c.peer, Mode: c.mode, Error: c.err, PeerPath: c.path, PeerOS: c.peerOS, Token: c.token, Code: c.code, Forever: c.forever}
}

func (s *Service) publish(view View) {
	body, err := json.Marshal(view)
	if err != nil {
		return
	}
	s.emit(adapter.Event{SessionID: "remote", Kind: "remote", Data: string(body)})
}

func (s *Service) emit(ev adapter.Event) {
	select {
	case s.events <- ev:
	default:
	}
}

// emitSoon delivers ev even when picture frames have filled the queue.
// A transfer list that loses the race against the desktop looks frozen.
func (s *Service) emitSoon(ev adapter.Event) {
	select {
	case s.events <- ev:
		return
	default:
	}
	s.mu.Lock()
	s.urgent = append(s.urgent, ev)
	if len(s.urgent) > 32 {
		s.urgent = append([]adapter.Event(nil), s.urgent[len(s.urgent)-32:]...)
	}
	s.mu.Unlock()
}

func (s *Service) popUrgent() (adapter.Event, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.urgent) == 0 {
		return adapter.Event{}, false
	}
	ev := s.urgent[0]
	s.urgent[0] = adapter.Event{}
	s.urgent = s.urgent[1:]
	return ev, true
}

func (s *Service) sendUrgent(current *side) bool {
	for {
		ev, ok := s.popUrgent()
		if !ok {
			return true
		}
		select {
		case <-current.ctx.Done():
			return false
		case s.events <- ev:
		}
	}
}

// emitPicture keeps only the newest JPEG for the guest window.
// A queue of older pictures is what makes a low ping still feel late.
func (s *Service) emitPicture(current *side, jpeg string) {
	s.emitCoalesced(current, &s.picture, &s.pictureHot, "remote-frame", jpeg)
}

func videoEventJSON(meta map[string]any, payload []byte) (string, error) {
	key, _ := meta["key"].(bool)
	codec, _ := meta["codec"].(string)
	desc, _ := meta["desc"].(string)
	ev := map[string]any{
		"key":  key,
		"w":    numberField(meta["w"]),
		"h":    numberField(meta["h"]),
		"data": base64.StdEncoding.EncodeToString(payload),
	}
	if codec != "" {
		ev["codec"] = codec
	}
	if desc != "" {
		ev["desc"] = desc
	}
	body, err := json.Marshal(ev)
	if err != nil {
		return "", err
	}
	return string(body), nil
}

func cursorEventJSON(meta map[string]any, payload []byte) (string, error) {
	ev := map[string]any{
		"x":       floatField(meta["x"]),
		"y":       floatField(meta["y"]),
		"visible": meta["visible"] == true,
		"showing": meta["showing"] == true,
		"arrow":   meta["arrow"] == true,
		"w":       numberField(meta["w"]),
		"h":       numberField(meta["h"]),
		"hx":      numberField(meta["hx"]),
		"hy":      numberField(meta["hy"]),
	}
	if len(payload) > 0 {
		ev["png"] = base64.StdEncoding.EncodeToString(payload)
	}
	body, err := json.Marshal(ev)
	if err != nil {
		return "", err
	}
	return string(body), nil
}

func numberField(v any) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case json.Number:
		i, _ := n.Int64()
		return int(i)
	default:
		return 0
	}
}

func floatField(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case json.Number:
		f, _ := n.Float64()
		return f
	default:
		return 0
	}
}

func (s *Service) emitCoalesced(current *side, slot *string, hot *bool, kind, data string) {
	s.mu.Lock()
	*slot = data
	start := !*hot
	*hot = true
	s.mu.Unlock()
	if start {
		go s.flushCoalesced(current, slot, hot, kind)
	}
}

func (s *Service) flushCoalesced(current *side, slot *string, hot *bool, kind string) {
	for {
		s.mu.Lock()
		data := *slot
		*slot = ""
		if data == "" || s.side != current {
			*hot = false
			s.mu.Unlock()
			return
		}
		s.mu.Unlock()
		if !s.sendUrgent(current) {
			s.mu.Lock()
			*hot = false
			s.mu.Unlock()
			return
		}
		ev := adapter.Event{SessionID: "remote", Kind: adapter.EventKind(kind), Data: data}
		select {
		case <-current.ctx.Done():
			s.mu.Lock()
			*hot = false
			*slot = ""
			s.mu.Unlock()
			return
		case s.events <- ev:
		}
	}
}

func waitAddr(ready <-chan string) (string, error) {
	timer := time.NewTimer(20 * time.Second)
	defer timer.Stop()
	select {
	case addr := <-ready:
		if addr == "" {
			return "", fmt.Errorf("the remote session did not start")
		}
		return addr, nil
	case <-timer.C:
		return "", fmt.Errorf("the remote session did not start")
	}
}

func normalizeMode(mode string) string {
	switch mode {
	case "play", "assist", "desk":
		return mode
	default:
		return "desk"
	}
}
