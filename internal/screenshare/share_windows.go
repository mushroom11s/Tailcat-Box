//go:build windows

package screenshare

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"sync"
	"time"

	"github.com/mushroom11s/tailcat-box/internal/chat"
	"github.com/mushroom11s/tailcat-box/internal/deskcap"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

const (
	frameEvent  = "tailcat:screen-frame"
	cursorEvent = "tailcat:screen-cursor"
)

var grab struct {
	mu     sync.Mutex
	cancel context.CancelFunc
}

// Start grabs the desktop with the same DXGI and H.264 path as remote control
// and emits packed frames to the page. The page forwards them on the call.
func Start(ctx context.Context) error {
	if ctx == nil {
		return ErrUnavailable
	}
	grab.mu.Lock()
	defer grab.mu.Unlock()
	if grab.cancel != nil {
		return nil
	}
	runCtx, cancel := context.WithCancel(ctx)
	grab.cancel = cancel
	deskcap.ResetMotion()
	go loop(runCtx)
	return nil
}

// Stop ends the grab and releases the encoder when this share owned it.
func Stop() {
	grab.mu.Lock()
	cancel := grab.cancel
	grab.cancel = nil
	grab.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	deskcap.Release()
}

func loop(ctx context.Context) {
	timer := time.NewTimer(time.Millisecond)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		started := time.Now()
		pic, err := deskcap.MotionPicture(2560, 1440)
		if err == nil && len(pic.Data) > 0 && len(pic.Data) <= 1_500_000 {
			emitPicture(ctx, pic)
		}
		if err == nil && pic.CursorOn {
			emitCursor(ctx, pic)
		}
		wait := pace(time.Since(started))
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		timer.Reset(wait)
	}
}

func emitPicture(ctx context.Context, pic deskcap.Picture) {
	kind := "remote-video"
	meta := map[string]any{"type": kind, "key": pic.Key, "w": pic.W, "h": pic.H}
	if pic.Codec == "jpeg" {
		meta["type"] = "remote-frame"
		meta["codec"] = "jpeg"
	} else if pic.Name != "" {
		meta["codec"] = pic.Name
	}
	if pic.Key && len(pic.Desc) > 0 {
		meta["desc"] = base64.StdEncoding.EncodeToString(pic.Desc)
	}
	frame, err := chat.Pack(meta, pic.Data)
	if err != nil {
		return
	}
	runtime.EventsEmit(ctx, frameEvent, base64.StdEncoding.EncodeToString(frame))
}

func emitCursor(ctx context.Context, pic deskcap.Picture) {
	body := map[string]any{
		"type": "cursor", "x": pic.CursorX, "y": pic.CursorY, "visible": pic.CursorVisible,
		"w": pic.CursorW, "h": pic.CursorH, "hx": pic.CursorHotX, "hy": pic.CursorHotY,
	}
	if len(pic.CursorPNG) > 0 && len(pic.CursorPNG) <= 256_000 {
		body["png"] = base64.StdEncoding.EncodeToString(pic.CursorPNG)
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return
	}
	runtime.EventsEmit(ctx, cursorEvent, string(raw))
}
