package remote

import (
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/mushroom11s/tailcat-box/internal/adapter"
	"github.com/mushroom11s/tailcat-box/internal/chat"
)

const (
	clipChunk    = 64 * 1024
	clipMaxFile  = 1 << 30
	clipMaxFiles = 20
)

type clipFile struct {
	Name string
	Path string
	Size int64
}

type clipFileIn struct {
	batch string
	index int
	name  string
	size  int64
	got   int64
	path  string
	file  *os.File
}

type clipBatch struct {
	count int
	paste bool
	dir   string
	paths []string
	done  int
}

type transferView struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Offset int64  `json:"offset"`
	Size   int64  `json:"size"`
	Dir    string `json:"dir"`
	Status string `json:"status"`
}

var (
	readClipboardFiles  = readClipboardFilesOS
	writeClipboardFiles = writeClipboardFilesOS
)

func clipSig(files []clipFile) string {
	var b strings.Builder
	for _, file := range files {
		b.WriteString(file.Name)
		b.WriteByte(0)
		b.WriteString(strconv.FormatInt(file.Size, 10))
		b.WriteByte(0)
	}
	return b.String()
}

func (s *Service) watchHostClipboard(current *side) {
	var lastText, lastSig string
	ticker := time.NewTicker(400 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-current.ctx.Done():
			return
		case <-ticker.C:
		}
		s.mu.Lock()
		if s.side != current || current.role != "host" || current.state != "live" || current.room == nil || current.peer == "" {
			s.mu.Unlock()
			return
		}
		ownText, ownFiles := s.ownText, s.ownFiles
		room, peer := current.room, current.peer
		s.mu.Unlock()
		files, _ := readClipboardFiles()
		sig := clipSig(files)
		if sig != "" && sig != lastSig && sig != ownFiles {
			lastSig = sig
			s.mu.Lock()
			s.ownFiles = sig
			s.mu.Unlock()
			s.sendClipboardFiles(files, false)
			continue
		}
		text, err := readClipboardText()
		if err != nil || text == "" || text == lastText || text == ownText {
			continue
		}
		if len(text) > 256*1024 {
			text = text[:256*1024]
		}
		lastText = text
		s.mu.Lock()
		s.ownText = text
		s.mu.Unlock()
		_ = sendOnce(room, peer, map[string]any{"type": "remote-clip", "text": text})
	}
}

func (s *Service) sendClipboardFiles(files []clipFile, paste bool) {
	if len(files) > clipMaxFiles {
		files = files[:clipMaxFiles]
	}
	s.mu.Lock()
	current := s.side
	if current == nil || current.state != "live" || current.room == nil || current.peer == "" {
		s.mu.Unlock()
		return
	}
	room, peer, role := current.room, current.peer, current.role
	s.mu.Unlock()
	dir := "out"
	if role == "host" {
		dir = "in"
	}
	batch := strconv.FormatInt(time.Now().UnixNano(), 36)
	for index, file := range files {
		id := batch + "-" + strconv.Itoa(index)
		label := clipLabel(file.Name)
		if file.Size > clipMaxFile {
			s.noteTransfer(transferView{ID: id, Name: label, Size: file.Size, Dir: dir, Status: "error"})
			continue
		}
		// Show the row before the first byte is on the wire. A small file
		// otherwise jumps straight to done and the list never opens.
		s.noteTransfer(transferView{ID: id, Name: label, Offset: 0, Size: file.Size, Dir: dir, Status: "active"})
		if file.Size == 0 {
			meta := map[string]any{
				"type": "remote-clip-file", "id": id, "batch": batch, "name": file.Name,
				"size": file.Size, "index": index, "count": len(files), "offset": 0, "paste": paste,
			}
			if err := sendPacket(room, peer, meta, nil); err != nil {
				s.noteTransfer(transferView{ID: id, Name: label, Size: file.Size, Dir: dir, Status: "error"})
				return
			}
			s.noteTransfer(transferView{ID: id, Name: label, Size: file.Size, Dir: dir, Status: "done"})
			continue
		}
		handle, err := os.Open(file.Path)
		if err != nil {
			s.noteTransfer(transferView{ID: id, Name: label, Size: file.Size, Dir: dir, Status: "error"})
			continue
		}
		offset := int64(0)
		var marked time.Time
		for {
			buf := make([]byte, clipChunk)
			n, readErr := handle.Read(buf)
			if n > 0 {
				meta := map[string]any{
					"type":   "remote-clip-file",
					"id":     id,
					"batch":  batch,
					"name":   file.Name,
					"size":   file.Size,
					"index":  index,
					"count":  len(files),
					"offset": offset,
					"paste":  paste,
				}
				if err := sendPacket(room, peer, meta, buf[:n]); err != nil {
					s.noteTransfer(transferView{ID: id, Name: label, Offset: offset, Size: file.Size, Dir: dir, Status: "error"})
					handle.Close()
					return
				}
				offset += int64(n)
				if time.Since(marked) > 200*time.Millisecond || offset >= file.Size {
					marked = time.Now()
					status := "active"
					if offset >= file.Size {
						status = "done"
					}
					s.noteTransfer(transferView{ID: id, Name: label, Offset: offset, Size: file.Size, Dir: dir, Status: status})
				}
			}
			if readErr == io.EOF {
				break
			}
			if readErr != nil {
				s.noteTransfer(transferView{ID: id, Name: label, Offset: offset, Size: file.Size, Dir: dir, Status: "error"})
				break
			}
		}
		handle.Close()
	}
}

func (s *Service) takeClipFile(current *side, meta map[string]any, payload []byte) {
	id, _ := meta["id"].(string)
	name, _ := meta["name"].(string)
	batch, _ := meta["batch"].(string)
	name = strings.TrimSpace(name)
	if id == "" || name == "" || batch == "" || len(payload) == 0 && numberMeta(meta["size"]) > 0 {
		return
	}
	size := numberMeta(meta["size"])
	offset := numberMeta(meta["offset"])
	if size < 0 || size > clipMaxFile || offset < 0 || offset > size {
		return
	}
	index := int(numberMeta(meta["index"]))
	count := int(numberMeta(meta["count"]))
	paste, _ := meta["paste"].(bool)
	if count < 1 || count > clipMaxFiles || index < 0 || index >= count {
		return
	}
	s.clipMu.Lock()
	defer s.clipMu.Unlock()
	if s.clipFiles == nil {
		s.clipFiles = map[string]*clipFileIn{}
	}
	if s.clipBatches == nil {
		s.clipBatches = map[string]*clipBatch{}
	}
	batchDir := filepath.Join(os.TempDir(), "tailcat-clip", safeClipName(batch))
	job := s.clipFiles[id]
	if job == nil {
		if err := os.MkdirAll(batchDir, 0o700); err != nil {
			s.noteTransfer(transferView{ID: id, Name: name, Size: size, Dir: "in", Status: "error"})
			return
		}
		path, err := clipDest(batchDir, name)
		if err != nil {
			s.noteTransfer(transferView{ID: id, Name: name, Size: size, Dir: "in", Status: "error"})
			return
		}
		file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			s.noteTransfer(transferView{ID: id, Name: name, Size: size, Dir: "in", Status: "error"})
			return
		}
		job = &clipFileIn{batch: batch, index: index, name: name, size: size, path: path, file: file}
		s.clipFiles[id] = job
	}
	if _, err := job.file.WriteAt(payload, offset); err != nil {
		s.noteTransfer(transferView{ID: id, Name: name, Offset: job.got, Size: size, Dir: "in", Status: "error"})
		return
	}
	if end := offset + int64(len(payload)); end > job.got {
		job.got = end
	}
	status := "active"
	if job.got >= job.size {
		status = "done"
		job.file.Close()
	}
	s.noteTransfer(transferView{ID: id, Name: name, Offset: job.got, Size: job.size, Dir: "in", Status: status})
	group := s.clipBatches[batch]
	if group == nil {
		group = &clipBatch{count: count, paste: paste, dir: batchDir, paths: make([]string, count)}
		s.clipBatches[batch] = group
	}
	if job.got < job.size || group.paths[index] != "" {
		return
	}
	group.paths[index] = job.path
	group.done++
	if group.done < group.count {
		return
	}
	s.finishClipBatch(current, group)
}

func (s *Service) finishClipBatch(current *side, group *clipBatch) {
	roots := clipboardRoots(group.dir, group.paths)
	if len(roots) == 0 {
		return
	}
	var predicted []clipFile
	for _, root := range roots {
		predicted = append(predicted, expandClipEntries([]clipFile{{Name: filepath.Base(root), Path: root}})...)
	}
	sig := clipSig(predicted)
	s.mu.Lock()
	s.ownFiles = sig
	if current.role == "guest" {
		s.lastFiles = sig
	}
	role := current.role
	inject := s.inject
	if role == "host" && group.paste {
		if inject == nil {
			inject = openInjector()
			s.inject = inject
		}
	}
	s.mu.Unlock()
	if err := writeClipboardFiles(roots); err != nil {
		return
	}
	// The file arrives after the controlling finger has already let go of
	// Ctrl. Holding the modifier down here leaves it stuck on the far side.
	if role == "host" && group.paste && inject != nil {
		pressPaste(inject, false)
	}
}

func (s *Service) noteTransfer(item transferView) {
	if item.Dir == "in" {
		s.mu.Lock()
		role := ""
		if s.side != nil {
			role = s.side.role
		}
		s.mu.Unlock()
		if role == "host" {
			return
		}
	}
	raw, err := json.Marshal(item)
	if err != nil {
		return
	}
	s.emitSoon(adapter.Event{SessionID: "remote", Kind: "remote-transfer", Data: string(raw)})
}

func pressPaste(inject Injector, hold bool) {
	mod := pasteModifier()
	_ = inject.Key(mod, true)
	_ = inject.Key("KeyV", true)
	_ = inject.Key("KeyV", false)
	_ = inject.Key(mod, false)
	if hold {
		_ = inject.Key(mod, true)
	}
}

func safeClipName(name string) string {
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	if name == "." || name == "" || name == "/" || name == ".." {
		return "file"
	}
	return name
}

func safeClipRel(name string) string {
	name = strings.ReplaceAll(name, "\\", "/")
	var parts []string
	for _, part := range strings.Split(name, "/") {
		part = strings.TrimSpace(part)
		if part == "" || part == "." || part == ".." || strings.Contains(part, ":") {
			continue
		}
		parts = append(parts, part)
	}
	if len(parts) == 0 {
		return "file"
	}
	return strings.Join(parts, "/")
}

func clipLabel(name string) string {
	name = safeClipRel(name)
	if i := strings.LastIndex(name, "/"); i >= 0 && i+1 < len(name) {
		return name[i+1:]
	}
	return name
}

// expandClipEntries turns a clipboard drop into the files to send.
// A directory is walked so copying a folder is not silently ignored.
func expandClipEntries(entries []clipFile) []clipFile {
	var out []clipFile
	for _, entry := range entries {
		if len(out) >= clipMaxFiles || entry.Path == "" {
			break
		}
		info, err := os.Stat(entry.Path)
		if err != nil {
			continue
		}
		if !info.IsDir() {
			name := entry.Name
			if name == "" {
				name = filepath.Base(entry.Path)
			}
			out = append(out, clipFile{Name: safeClipRel(name), Path: entry.Path, Size: info.Size()})
			continue
		}
		parent := filepath.Dir(entry.Path)
		_ = filepath.WalkDir(entry.Path, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			if len(out) >= clipMaxFiles {
				return fs.SkipAll
			}
			rel, relErr := filepath.Rel(parent, path)
			if relErr != nil || rel == "." || strings.HasPrefix(rel, "..") {
				return nil
			}
			fi, infoErr := d.Info()
			if infoErr != nil {
				return nil
			}
			out = append(out, clipFile{Name: safeClipRel(filepath.ToSlash(rel)), Path: path, Size: fi.Size()})
			return nil
		})
	}
	return out
}

// clipboardRoots is what the far clipboard should hold. Files copied from
// one folder become that folder, so a paste recreates it instead of spilling
// the contents loose.
func clipboardRoots(batchDir string, paths []string) []string {
	clean := filepath.Clean(batchDir)
	seen := map[string]struct{}{}
	var roots []string
	for _, path := range paths {
		if path == "" {
			continue
		}
		rel, err := filepath.Rel(clean, path)
		if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
			continue
		}
		top := rel
		if i := strings.IndexAny(rel, `/\`); i >= 0 {
			top = rel[:i]
		}
		root := filepath.Join(clean, top)
		if _, ok := seen[root]; ok {
			continue
		}
		seen[root] = struct{}{}
		roots = append(roots, root)
	}
	return roots
}

func clipDest(dir, name string) (string, error) {
	rel := filepath.Clean(filepath.FromSlash(safeClipRel(name)))
	if rel == "." || rel == "" || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return "", ErrInput
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	path := filepath.Join(dir, rel)
	cleanDir := filepath.Clean(dir)
	cleanPath := filepath.Clean(path)
	if cleanPath != cleanDir && !strings.HasPrefix(cleanPath, cleanDir+string(os.PathSeparator)) {
		return "", ErrInput
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	return path, nil
}

func numberMeta(value any) int64 {
	switch n := value.(type) {
	case float64:
		return int64(n)
	case int:
		return int64(n)
	case int64:
		return n
	case json.Number:
		parsed, _ := n.Int64()
		return parsed
	default:
		return 0
	}
}

func sendPacket(room adapter.Room, peer string, meta map[string]any, payload []byte) error {
	if room == nil || peer == "" {
		return errNoPeer
	}
	frame, err := chat.Pack(meta, payload)
	if err != nil {
		return err
	}
	sender, ok := room.(adapter.PeerSender)
	if !ok {
		return errNoPeer
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	return sender.SendEnvelopeTo(ctx, peer, portRemote, frame)
}

var errNoPeer = errString("no peer")

type errString string

func (e errString) Error() string { return string(e) }
