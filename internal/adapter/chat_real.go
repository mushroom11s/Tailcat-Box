package adapter

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"sync"

	"github.com/tailscale/tailcat"
	"tailscale.com/tailcfg"
	"tailscale.com/types/key"
)

// maxChatFrame bounds one inbound chat stream. Phase 2 raised the phase 1
// 1 MiB cap so a whole-file envelope can arrive intact.
const maxChatFrame = 64 << 20

type realRoom struct {
	real    *Real
	srv     *tailcat.Server
	id      string
	addr    string
	peer    string
	derpURL string
	events  chan ChatEvent
	ctx     context.Context
	cancel  context.CancelFunc
	once    sync.Once
	mu      sync.Mutex
	done    bool
	// dialKey is this room's node identity. Outbound TCP streams reuse it so
	// every DialTCPPort shares one Tailcat tunnel / key pair (not a fresh
	// ephemeral client per envelope, and not yamux).
	dialKey key.NodePrivate
	dialMu  sync.Mutex
	dialers map[string]*tailcat.Client
}

func (r *Real) StartRoom(ctx context.Context, opts RoomOpts) (Room, error) {
	if opts.SessionID == "" {
		return nil, fmt.Errorf("session id is required")
	}
	ctx, cancel := context.WithCancel(ctx)
	room := &realRoom{
		real:    r,
		id:      opts.SessionID,
		events:  make(chan ChatEvent, 256),
		ctx:     ctx,
		cancel:  cancel,
		dialers: map[string]*tailcat.Client{},
	}
	srv := &tailcat.Server{Logf: func(string, ...any) {}}
	if err := applyRoomKey(srv, opts.PrivateKeyJSON); err != nil {
		cancel()
		return nil, err
	}
	// Materialize the server key before Start so dial-out can reuse the same
	// identity. Start would otherwise generate an unreadable ephemeral key.
	if srv.Key.IsZero() {
		srv.Key = key.NewNode()
	}
	room.dialKey = srv.Key
	netOpts := r.NetworkOpts()
	if opts.Region != "" || opts.DERPMapURL != "" {
		netOpts = NetworkOpts{Region: opts.Region, DERPMapURL: opts.DERPMapURL}
	}
	room.derpURL = netOpts.DERPMapURL
	if netOpts.DERPMapURL != "" {
		srv.DERPMapURL = netOpts.DERPMapURL
	}
	if rid := r.resolveRegionID(ctx, netOpts); rid != 0 {
		srv.RegionID = tailcfg.DERPRegionID(rid)
	}
	srv.OnTCP = func(port uint16) func(net.Conn) {
		switch port {
		case 1, 100, 101, 102, 103, 104:
		default:
			return nil
		}
		return func(c net.Conn) {
			defer c.Close()
			data, _ := io.ReadAll(io.LimitReader(c, maxChatFrame))
			room.emit(ChatEvent{SessionID: room.id, Kind: ChatEventInbound, Port: port, Data: data})
		}
	}
	if err := srv.Start(); err != nil {
		cancel()
		return nil, err
	}
	room.srv = srv
	room.addr = string(srv.TailcatAddr())
	r.mu.Lock()
	if r.chatRooms == nil {
		r.chatRooms = map[string]*realRoom{}
	}
	// A second start for the same session replaces only that listener.
	// Other chat rooms stay up.
	if old := r.chatRooms[room.id]; old != nil && old != room {
		delete(r.chatRooms, room.id)
		r.mu.Unlock()
		_ = old.Close()
		r.mu.Lock()
	}
	r.chatRooms[room.id] = room
	r.mu.Unlock()
	room.emit(ChatEvent{SessionID: room.id, Kind: ChatEventReady, Address: room.addr})
	go func() {
		<-ctx.Done()
		_ = room.Close()
	}()
	return room, nil
}

func applyRoomKey(srv *tailcat.Server, keyJSON string) error {
	if keyJSON == "" {
		return nil
	}
	var pk tailcat.PrivateKey
	if err := json.Unmarshal([]byte(keyJSON), &pk); err != nil || pk.Private.IsZero() {
		return fmt.Errorf("saved key is not a Tailcat private key")
	}
	srv.Key = pk.Private
	var zero tailcat.PresharedKey
	if pk.Public.PresharedKey != zero {
		srv.PresharedKey = pk.Public.PresharedKey
	}
	return nil
}

func (r *realRoom) emit(ev ChatEvent) {
	r.mu.Lock()
	if r.done {
		r.mu.Unlock()
		return
	}
	ch := r.events
	ctx := r.ctx
	r.mu.Unlock()
	// Block rather than drop: parallel miao-chunk streams must not lose frames.
	select {
	case ch <- ev:
	case <-ctx.Done():
	}
}

func (r *realRoom) SessionID() string { return r.id }
func (r *realRoom) Address() string   { return r.addr }
func (r *realRoom) Events() <-chan ChatEvent {
	return r.events
}

func (r *realRoom) SetPeer(addr string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.done {
		return fmt.Errorf("room closed")
	}
	r.peer = addr
	return nil
}

func (r *realRoom) peerClient(peer string) (*tailcat.Client, error) {
	r.dialMu.Lock()
	defer r.dialMu.Unlock()
	if r.dialers == nil {
		return nil, fmt.Errorf("room closed")
	}
	if cl := r.dialers[peer]; cl != nil {
		return cl, nil
	}
	cl := &tailcat.Client{
		Server: tailcat.Addr(peer),
		Key:    r.dialKey,
		Logf:   func(string, ...any) {},
	}
	r.real.applyClientNet(cl)
	r.dialers[peer] = cl
	return cl, nil
}

func (r *realRoom) SendEnvelope(ctx context.Context, port uint16, frame []byte) error {
	r.mu.Lock()
	peer := r.peer
	r.mu.Unlock()
	return r.SendEnvelopeTo(ctx, peer, port, frame)
}

func (r *realRoom) SendEnvelopeTo(ctx context.Context, peer string, port uint16, frame []byte) error {
	r.mu.Lock()
	done := r.done
	r.mu.Unlock()
	if done {
		return fmt.Errorf("room closed")
	}
	if peer == "" {
		return fmt.Errorf("no peer")
	}
	cl, err := r.peerClient(peer)
	if err != nil {
		return err
	}
	conn, err := cl.DialTCPPort(ctx, port)
	if err != nil {
		r.dropClient(peer, cl)
		return err
	}
	if err := writeAndHalfClose(conn, frame); err != nil {
		r.dropClient(peer, cl)
		return err
	}
	return nil
}

// dropClient forgets a dialer that just failed. The next send builds a new
// one, so an early miss (the other computer is not reachable yet) does not
// stick for the rest of the visit.
func (r *realRoom) dropClient(peer string, cl *tailcat.Client) {
	r.dialMu.Lock()
	if r.dialers != nil && r.dialers[peer] == cl {
		delete(r.dialers, peer)
	}
	r.dialMu.Unlock()
	if cl != nil {
		cl.Close()
	}
}

func (r *realRoom) Close() error {
	r.once.Do(func() {
		r.mu.Lock()
		r.done = true
		srv := r.srv
		r.srv = nil
		r.mu.Unlock()
		r.cancel()
		r.dialMu.Lock()
		dialers := r.dialers
		r.dialers = nil
		r.dialMu.Unlock()
		for _, cl := range dialers {
			_ = cl.Close()
		}
		if srv != nil {
			_ = srv.Close()
		}
		r.real.mu.Lock()
		if r.real.chatRooms[r.id] == r {
			delete(r.real.chatRooms, r.id)
		}
		r.real.mu.Unlock()
		close(r.events)
	})
	return nil
}

var _ ChatAdapter = (*Real)(nil)
