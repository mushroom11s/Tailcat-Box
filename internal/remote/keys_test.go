package remote

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/mushroom11s/tailcat-box/internal/adapter"
	"github.com/mushroom11s/tailcat-box/internal/chat"
)

func TestShortcutKeysHavePlatformCodes(t *testing.T) {
	for _, code := range []string{"F5", "Delete", "Minus", "ControlLeft", "MetaLeft", "NumpadEnter"} {
		keys, ok := domKey(code)
		if !ok || keys.win == 0 || keys.linux == 0 || keys.mac == 0 {
			t.Fatalf("%s %#v ok=%v", code, keys, ok)
		}
	}
	if !extendedKey("ArrowLeft") || extendedKey("KeyA") {
		t.Fatal("extended flags")
	}
}

func TestHandleKeyPastesANewClipboardAndRepeatsAsAKey(t *testing.T) {
	orig := readClipboardText
	readClipboardText = func() (string, error) { return "你好", nil }
	t.Cleanup(func() { readClipboardText = orig })
	release := make(chan struct{})
	close(release)
	hold := &holdRoom{entered: make(chan struct{}), release: release}
	svc := New(adapter.NewFake())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	current := &side{role: "guest", state: "live", peer: "tc:peer", room: hold, ctx: ctx}
	svc.mu.Lock()
	svc.side = current
	svc.mu.Unlock()
	if err := svc.HandleKey("KeyV", true, true, false); err != nil {
		t.Fatal(err)
	}
	waitSent(t, hold, 1)
	meta, _, err := chat.Unpack(lastFrame(hold))
	if err != nil {
		t.Fatal(err)
	}
	if meta["type"] != "remote-paste" || meta["text"] != "你好" || meta["hold"] != true {
		t.Fatalf("meta %#v", meta)
	}
	if err := svc.HandleKey("KeyV", false, true, false); err != nil {
		t.Fatal(err)
	}
	if err := svc.HandleKey("KeyV", true, true, false); err != nil {
		t.Fatal(err)
	}
	waitSent(t, hold, 2)
	meta, _, err = chat.Unpack(lastFrame(hold))
	if err != nil {
		t.Fatal(err)
	}
	if meta["type"] != "remote-input" || meta["code"] != "KeyV" {
		t.Fatalf("repeat meta %#v", meta)
	}
}

func TestApplyPasteWritesTheClipboardAndPressesPaste(t *testing.T) {
	orig := writeClipboardText
	var got string
	writeClipboardText = func(text string) error {
		got = text
		return nil
	}
	t.Cleanup(func() { writeClipboardText = orig })
	tap := &tape{}
	svc := New(adapter.NewFake())
	svc.SetInjector(tap)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	current := &side{role: "host", state: "live", ctx: ctx}
	svc.mu.Lock()
	svc.side = current
	svc.mu.Unlock()
	svc.applyPaste(current, map[string]any{"text": "copied", "hold": true})
	if got != "copied" {
		t.Fatalf("clipboard %q", got)
	}
	mod := pasteModifier()
	if strings.Join(tap.keys, ",") != mod+",KeyV,"+mod {
		t.Fatalf("keys %v", tap.keys)
	}
}

func waitSent(t *testing.T, hold *holdRoom, n int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		hold.mu.Lock()
		got := hold.sent
		hold.mu.Unlock()
		if got >= n {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("sent %d, want %d", n, n)
}

func lastFrame(hold *holdRoom) []byte {
	hold.mu.Lock()
	defer hold.mu.Unlock()
	return append([]byte(nil), hold.last...)
}
