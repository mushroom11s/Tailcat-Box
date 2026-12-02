package remote

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/mushroom11s/tailcat-box/internal/adapter"
	"github.com/mushroom11s/tailcat-box/internal/chat"
)

func TestHostReleaseKeepsTheControlCode(t *testing.T) {
	release := make(chan struct{})
	close(release)
	hold := &holdRoom{entered: make(chan struct{}), release: release}
	svc := New(adapter.NewFake())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	current := &side{role: "host", state: "live", peer: "tc:peer", attempt: "visit", room: hold, ctx: ctx}
	svc.mu.Lock()
	svc.side = current
	svc.mu.Unlock()
	svc.Release()
	if svc.side != current || current.state != "listening" || current.peer != "" {
		t.Fatalf("state=%s peer=%q kept=%v", current.state, current.peer, svc.side == current)
	}
	meta, _, err := chat.Unpack(lastFrame(hold))
	if err != nil || meta["type"] != "remote-end" {
		t.Fatalf("%v %#v", err, meta)
	}
}

func TestPictureSizeFollowsTheChoice(t *testing.T) {
	w, h := pictureSize("1440p", adapter.PathDERP)
	if w != 2560 || h != 1440 {
		t.Fatalf("choice %d %d", w, h)
	}
	w, h = pictureSize("", adapter.PathDirect)
	if w != 2560 || h != 1440 {
		t.Fatalf("direct %d %d", w, h)
	}
	w, h = pictureSize("", adapter.PathDERP)
	if w != 1280 || h != 720 {
		t.Fatalf("relay %d %d", w, h)
	}
	if _, ok := normalizePicture("4k"); ok {
		t.Fatal("accepted an unknown size")
	}
}

func TestHostStoresThePictureChoice(t *testing.T) {
	svc := New(adapter.NewFake())
	current := &side{role: "host", state: "live"}
	svc.mu.Lock()
	svc.side = current
	svc.mu.Unlock()
	frame, err := chat.Pack(map[string]any{"type": "remote-quality", "id": "1080p"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	svc.onFrame(current, frame)
	if current.picture != "1080p" {
		t.Fatalf("picture %q", current.picture)
	}
}

func TestHandleKeySendsACopiedFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "note.txt")
	if err := os.WriteFile(path, []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	orig := readClipboardFiles
	readClipboardFiles = func() ([]clipFile, error) {
		return []clipFile{{Name: "note.txt", Path: path, Size: 2}}, nil
	}
	t.Cleanup(func() { readClipboardFiles = orig })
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
	meta, payload, err := chat.Unpack(lastFrame(hold))
	if err != nil {
		t.Fatal(err)
	}
	if meta["type"] != "remote-clip-file" || meta["name"] != "note.txt" || string(payload) != "hi" || meta["paste"] != true {
		t.Fatalf("meta %#v payload %q", meta, payload)
	}
}

func TestReceivedFileLandsOnTheClipboardAndIsPasted(t *testing.T) {
	var got []string
	orig := writeClipboardFiles
	writeClipboardFiles = func(paths []string) error {
		got = append([]string(nil), paths...)
		return nil
	}
	t.Cleanup(func() { writeClipboardFiles = orig })
	tap := &tape{}
	svc := New(adapter.NewFake())
	svc.SetInjector(tap)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	current := &side{role: "host", state: "live", ctx: ctx}
	svc.mu.Lock()
	svc.side = current
	svc.mu.Unlock()
	svc.takeClipFile(current, map[string]any{
		"id": "a-0", "batch": "a", "name": "note.txt", "size": float64(2),
		"index": float64(0), "count": float64(1), "offset": float64(0), "paste": true,
	}, []byte("hi"))
	if len(got) != 1 {
		t.Fatalf("clipboard %#v", got)
	}
	body, err := os.ReadFile(got[0])
	if err != nil || string(body) != "hi" {
		t.Fatalf("file %q %v", body, err)
	}
	mod := pasteModifier()
	if len(tap.keys) < 3 || tap.keys[0] != mod || tap.keys[1] != "KeyV" {
		t.Fatalf("keys %v", tap.keys)
	}
}
