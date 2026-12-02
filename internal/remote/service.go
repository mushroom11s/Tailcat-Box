package remote

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/mushroom11s/tailcat-box/internal/adapter"
	"github.com/mushroom11s/tailcat-box/internal/chat"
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
}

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
	pingBusy  bool
	// accepted means this visit was allowed. A trusted computer allows at
	// once, before the path back to it can carry the answer, so a later
	// hello from the same visit is answered again.
	accepted   bool
	allowBusy  bool
	allowFails int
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
	view := s.viewLocked()
	s.mu.Unlock()
	s.publish(view)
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
	s.mu.Lock()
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
	// The button must clear before the peer is told. sendTo retries for many
	// seconds when the other computer is already gone.
	s.publish(view)
	go s.closeAfterNotice(room, peer, attempt, cancel)
}

func (s *Service) closeAfterNotice(room adapter.Room, peer, attempt string, cancel context.CancelFunc) {
	if room != nil && peer != "" && attempt != "" {
		frame, err := chat.Pack(map[string]any{"type": "remote-end", "attempt": attempt}, nil)
		if err == nil {
			if sender, ok := room.(adapter.PeerSender); ok {
				ctx, cancelSend := context.WithTimeout(context.Background(), 1200*time.Millisecond)
				_ = sender.SendEnvelopeTo(ctx, peer, portRemote, frame)
				cancelSend()
			}
		}
	}
	if cancel != nil {
		cancel()
	}
	if room != nil {
		_ = room.Close()
	}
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
	s.mu.Unlock()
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
	return s.send(current, payload)
}

// SendFrame delivers one desktop JPEG to the computer that is watching.
// A frame already on the way is dropped so the picture never queues ahead of the mouse.
func (s *Service) SendFrame(jpeg string) {
	jpeg = strings.TrimSpace(jpeg)
	if jpeg == "" || len(jpeg) > 1_500_000 {
		return
	}
	s.mu.Lock()
	current := s.side
	if current == nil || current.role != "host" || current.state != "live" || current.peer == "" || current.room == nil || current.frameBusy {
		s.mu.Unlock()
		return
	}
	current.frameBusy = true
	peer := current.peer
	room := current.room
	s.mu.Unlock()
	go func() {
		defer func() {
			s.mu.Lock()
			if s.side == current {
				current.frameBusy = false
			}
			s.mu.Unlock()
		}()
		frame, err := chat.Pack(map[string]any{"type": "remote-frame", "jpeg": jpeg}, nil)
		if err != nil {
			return
		}
		sender, ok := room.(adapter.PeerSender)
		if !ok {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = sender.SendEnvelopeTo(ctx, peer, portRemote, frame)
		cancel()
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
	meta, _, err := chat.Unpack(frame)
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
	case "remote-ping":
		if current.role != "host" || current.state != "live" {
			return
		}
		id, _ := meta["id"].(string)
		id = strings.TrimSpace(id)
		if id == "" || len(id) > 64 || current.room == nil || current.peer == "" {
			return
		}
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
		s.emit(adapter.Event{SessionID: "remote", Kind: "remote-frame", Data: jpeg})
	case "rtc-offer", "rtc-answer", "rtc-hangup":
		raw, ok := chat.RawMeta(frame)
		if ok {
			s.emit(adapter.Event{SessionID: "remote", Kind: "remote-signal", Data: string(raw)})
		}
	}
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
	if current == nil {
		return
	}
	s.mu.Lock()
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
