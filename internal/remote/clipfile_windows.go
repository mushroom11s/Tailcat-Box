//go:build windows

package remote

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

var procDragQueryFile = windows.NewLazySystemDLL("shell32.dll").NewProc("DragQueryFileW")

const cfHdrop = 15

func readClipboardFilesOS() ([]clipFile, error) {
	if !openClipboard() {
		return nil, ErrInput
	}
	defer procCloseClipboard.Call()
	handle, _, _ := procGetClipboardData.Call(cfHdrop)
	if handle == 0 {
		return nil, nil
	}
	count, _, _ := procDragQueryFile.Call(handle, 0xFFFFFFFF, 0, 0)
	if count == 0 {
		return nil, nil
	}
	buf := make([]uint16, 32768)
	var out []clipFile
	for i := uintptr(0); i < count && len(out) < clipMaxFiles; i++ {
		n, _, _ := procDragQueryFile.Call(handle, i, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		if n == 0 {
			continue
		}
		path := windows.UTF16ToString(buf[:n])
		info, err := os.Stat(path)
		if err != nil || info.IsDir() {
			continue
		}
		out = append(out, clipFile{Name: filepath.Base(path), Path: path, Size: info.Size()})
	}
	return out, nil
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
