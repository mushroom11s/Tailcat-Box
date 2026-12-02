//go:build windows

package remote

import (
	"encoding/binary"
	"runtime"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var procDragQueryFile = windows.NewLazySystemDLL("shell32.dll").NewProc("DragQueryFileW")

var (
	ole32             = windows.NewLazySystemDLL("ole32.dll")
	procOleInitialize = ole32.NewProc("OleInitialize")
	clipOnce          sync.Once
	clipCh            chan clipCall
)

const cfHdrop = 15

type clipCall struct {
	resp chan clipResult
}

type clipResult struct {
	files []clipFile
	err   error
}

// Explorer renders CF_HDROP only when the reading thread has started OLE.
// A goroutine that calls GetClipboardData directly sees an empty clipboard,
// so a copied file never starts a transfer.
func readClipboardFilesOS() ([]clipFile, error) {
	clipOnce.Do(startClipThread)
	resp := make(chan clipResult, 1)
	select {
	case clipCh <- clipCall{resp: resp}:
	case <-time.After(time.Second):
		return nil, ErrInput
	}
	select {
	case result := <-resp:
		return result.files, result.err
	case <-time.After(3 * time.Second):
		return nil, ErrInput
	}
}

func startClipThread() {
	clipCh = make(chan clipCall)
	go func() {
		runtime.LockOSThread()
		_, _, _ = procOleInitialize.Call(0)
		for call := range clipCh {
			files, err := readClipboardFilesHere()
			call.resp <- clipResult{files: files, err: err}
		}
	}()
}

func readClipboardFilesHere() ([]clipFile, error) {
	if !openClipboardFor(40, 10*time.Millisecond) {
		return nil, ErrInput
	}
	handle, _, _ := procGetClipboardData.Call(cfHdrop)
	var paths []string
	if handle != 0 {
		paths = dropPaths(handle)
	}
	procCloseClipboard.Call()
	if len(paths) == 0 {
		return nil, nil
	}
	entries := make([]clipFile, 0, len(paths))
	for _, path := range paths {
		if path == "" || len(entries) >= clipMaxFiles {
			continue
		}
		entries = append(entries, clipFile{Name: filepathBase(path), Path: path})
	}
	return expandClipEntries(entries), nil
}

func filepathBase(path string) string {
	for i := len(path) - 1; i >= 0; i-- {
		if path[i] == '\\' || path[i] == '/' {
			return path[i+1:]
		}
	}
	return path
}

func dropPaths(handle uintptr) []string {
	if paths := pathsFromDragQuery(handle); len(paths) > 0 {
		return paths
	}
	return pathsFromLockedDrop(handle)
}

func pathsFromLockedDrop(handle uintptr) []string {
	size, _, _ := procGlobalSize.Call(handle)
	if size < 20 || size > 1<<20 {
		return nil
	}
	ptr, _, _ := procGlobalLock.Call(handle)
	if ptr == 0 {
		return nil
	}
	raw := make([]byte, size)
	copy(raw, unsafe.Slice((*byte)(unsafe.Pointer(ptr)), size))
	procGlobalUnlock.Call(handle)
	return parseDropBytes(raw)
}

func pathsFromDragQuery(handle uintptr) []string {
	count, _, _ := procDragQueryFile.Call(handle, 0xFFFFFFFF, 0, 0)
	if count == 0 {
		return nil
	}
	buf := make([]uint16, 32768)
	var paths []string
	for i := uintptr(0); i < count && len(paths) < clipMaxFiles; i++ {
		n, _, _ := procDragQueryFile.Call(handle, i, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		if n == 0 {
			continue
		}
		paths = append(paths, windows.UTF16ToString(buf[:n]))
	}
	return paths
}

func parseDropBytes(raw []byte) []string {
	if len(raw) < 20 {
		return nil
	}
	off := int(binary.LittleEndian.Uint32(raw[:4]))
	if off < 20 || off >= len(raw) {
		return nil
	}
	wide := binary.LittleEndian.Uint32(raw[16:20]) != 0
	body := raw[off:]
	if wide {
		return splitUTF16Z(body)
	}
	return splitANSZ(body)
}

func splitUTF16Z(body []byte) []string {
	if len(body) < 2 {
		return nil
	}
	var paths []string
	var cur []uint16
	for i := 0; i+1 < len(body); i += 2 {
		unit := binary.LittleEndian.Uint16(body[i:])
		if unit != 0 {
			cur = append(cur, unit)
			continue
		}
		if len(cur) == 0 {
			break
		}
		paths = append(paths, windows.UTF16ToString(cur))
		cur = nil
	}
	return paths
}

func splitANSZ(body []byte) []string {
	var paths []string
	start := 0
	for i := 0; i < len(body); i++ {
		if body[i] != 0 {
			continue
		}
		if i == start {
			break
		}
		paths = append(paths, string(body[start:i]))
		start = i + 1
	}
	return paths
}

func writeClipboardFilesOS(paths []string) error {
	if len(paths) == 0 {
		return nil
	}
	var wide []uint16
	for _, path := range paths {
		units, err := windows.UTF16FromString(path)
		if err != nil || len(units) == 0 {
			continue
		}
		wide = append(wide, units...)
	}
	if len(wide) == 0 {
		return ErrInput
	}
	wide = append(wide, 0)
	raw := make([]byte, 20+len(wide)*2)
	binary.LittleEndian.PutUint32(raw[0:], 20)
	binary.LittleEndian.PutUint32(raw[16:], 1)
	for i, unit := range wide {
		binary.LittleEndian.PutUint16(raw[20+i*2:], unit)
	}
	mem, _, _ := procGlobalAlloc.Call(0x0002, uintptr(len(raw)))
	if mem == 0 {
		return ErrInput
	}
	ptr, _, _ := procGlobalLock.Call(mem)
	if ptr == 0 {
		procGlobalFree.Call(mem)
		return ErrInput
	}
	copy(unsafe.Slice((*byte)(unsafe.Pointer(ptr)), len(raw)), raw)
	procGlobalUnlock.Call(mem)
	if !openClipboard() {
		procGlobalFree.Call(mem)
		return ErrInput
	}
	procEmptyClipboard.Call()
	set, _, _ := procSetClipboardData.Call(cfHdrop, mem)
	procCloseClipboard.Call()
	if set == 0 {
		procGlobalFree.Call(mem)
		return ErrInput
	}
	return nil
}
