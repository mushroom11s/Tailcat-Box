package remote

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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

func TestHostStoresTheFrameRate(t *testing.T) {
	svc := New(adapter.NewFake())
	current := &side{role: "host", state: "live"}
	svc.mu.Lock()
	svc.side = current
	svc.mu.Unlock()
	frame, err := chat.Pack(map[string]any{"type": "remote-fps", "fps": "30"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	svc.onFrame(current, frame)
	if current.fps != 30 {
		t.Fatalf("fps %d", current.fps)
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
	if len(tap.keys) < 2 || tap.keys[0] != mod || tap.keys[1] != "KeyV" {
		t.Fatalf("keys %v", tap.keys)
	}
}

func TestExpandClipEntriesReadsAFolder(t *testing.T) {
	dir := t.TempDir()
	folder := filepath.Join(dir, "notes")
	if err := os.Mkdir(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "a.txt"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := expandClipEntries([]clipFile{{Name: "notes", Path: folder}})
	if len(got) != 1 || got[0].Name != "notes/a.txt" || got[0].Size != 2 {
		t.Fatalf("%#v", got)
	}
}

func TestClipboardRootsKeepsAFolderTogether(t *testing.T) {
	dir := t.TempDir()
	nested := filepath.Join(dir, "notes", "a.txt")
	roots := clipboardRoots(dir, []string{nested, filepath.Join(dir, "notes", "b.txt")})
	if len(roots) != 1 || filepath.Base(roots[0]) != "notes" {
		t.Fatalf("%#v", roots)
	}
	loose := clipboardRoots(dir, []string{filepath.Join(dir, "c.txt")})
	if len(loose) != 1 || filepath.Base(loose[0]) != "c.txt" {
		t.Fatalf("%#v", loose)
	}
}

func TestClipDestStaysInTheBatch(t *testing.T) {
	dir := t.TempDir()
	path, err := clipDest(dir, "notes/a.txt")
	if err != nil || filepath.Base(path) != "a.txt" {
		t.Fatalf("%s %v", path, err)
	}
	escaped, err := clipDest(dir, "C:/Windows/notepad.exe")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(filepath.Clean(escaped), filepath.Clean(dir)) {
		t.Fatalf("escaped %s", escaped)
	}
}

func TestReceivedFolderIsOfferedAsOneDirectory(t *testing.T) {
	var got []string
	orig := writeClipboardFiles
	writeClipboardFiles = func(paths []string) error {
		got = append([]string(nil), paths...)
		return nil
	}
	t.Cleanup(func() { writeClipboardFiles = orig })
	svc := New(adapter.NewFake())
	svc.SetInjector(&tape{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	current := &side{role: "host", state: "live", ctx: ctx}
	svc.mu.Lock()
	svc.side = current
	svc.mu.Unlock()
	svc.takeClipFile(current, map[string]any{
		"id": "a-0", "batch": "a", "name": "notes/a.txt", "size": float64(2),
		"index": float64(0), "count": float64(1), "offset": float64(0), "paste": true,
	}, []byte("hi"))
	if len(got) != 1 || filepath.Base(got[0]) != "notes" {
		t.Fatalf("clipboard %#v", got)
	}
	body, err := os.ReadFile(filepath.Join(got[0], "a.txt"))
	if err != nil || string(body) != "hi" {
		t.Fatalf("file %q %v", body, err)
	}
}

func TestTransferProgressIsNotDroppedBehindPictures(t *testing.T) {
	svc := New(adapter.NewFake())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	current := &side{role: "guest", state: "live", ctx: ctx}
	svc.mu.Lock()
	svc.side = current
	svc.mu.Unlock()
	for i := 0; i < cap(svc.events); i++ {
		svc.events <- adapter.Event{Kind: "remote-frame", Data: "old"}
	}
	svc.noteTransfer(transferView{ID: "1", Name: "a.txt", Dir: "out", Status: "active"})
	svc.emitPicture(current, "frame")
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case ev := <-svc.events:
			if ev.Kind == "remote-transfer" && strings.Contains(ev.Data, `"a.txt"`) {
				return
			}
		case <-time.After(20 * time.Millisecond):
		}
	}
	t.Fatal("transfer progress was dropped")
}
