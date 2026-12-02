//go:build windows

package remote

import (
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	clipUser             = windows.NewLazySystemDLL("user32.dll")
	clipKernel           = windows.NewLazySystemDLL("kernel32.dll")
	procOpenClipboard    = clipUser.NewProc("OpenClipboard")
	procCloseClipboard   = clipUser.NewProc("CloseClipboard")
	procEmptyClipboard   = clipUser.NewProc("EmptyClipboard")
	procGetClipboardData = clipUser.NewProc("GetClipboardData")
	procSetClipboardData = clipUser.NewProc("SetClipboardData")
	procGlobalAlloc      = clipKernel.NewProc("GlobalAlloc")
	procGlobalLock       = clipKernel.NewProc("GlobalLock")
	procGlobalUnlock     = clipKernel.NewProc("GlobalUnlock")
	procGlobalFree       = clipKernel.NewProc("GlobalFree")
	procGlobalSize       = clipKernel.NewProc("GlobalSize")
)

const cfUnicodeText = 13

func readClipboardOS() (string, error) {
	if !openClipboard() {
		return "", ErrInput
	}
	defer procCloseClipboard.Call()
	handle, _, _ := procGetClipboardData.Call(cfUnicodeText)
	if handle == 0 {
		return "", nil
	}
	ptr, _, _ := procGlobalLock.Call(handle)
	if ptr == 0 {
		return "", nil
	}
	defer procGlobalUnlock.Call(handle)
	return windows.UTF16PtrToString((*uint16)(unsafe.Pointer(ptr))), nil
}

func writeClipboardOS(text string) error {
	chars, err := windows.UTF16FromString(text)
	if err != nil {
		return err
	}
	size := uintptr(len(chars) * 2)
	mem, _, _ := procGlobalAlloc.Call(0x0002, size)
	if mem == 0 {
		return ErrInput
	}
	ptr, _, _ := procGlobalLock.Call(mem)
	if ptr == 0 {
		procGlobalFree.Call(mem)
		return ErrInput
	}
	copy(unsafe.Slice((*uint16)(unsafe.Pointer(ptr)), len(chars)), chars)
	procGlobalUnlock.Call(mem)
	if !openClipboard() {
		procGlobalFree.Call(mem)
		return ErrInput
	}
	procEmptyClipboard.Call()
	set, _, _ := procSetClipboardData.Call(cfUnicodeText, mem)
	procCloseClipboard.Call()
	if set == 0 {
		procGlobalFree.Call(mem)
		return ErrInput
	}
	return nil
}

func openClipboard() bool {
	return openClipboardFor(8, 5*time.Millisecond)
}

func openClipboardFor(tries int, pause time.Duration) bool {
	if tries < 1 {
		tries = 1
	}
	for i := 0; i < tries; i++ {
		r, _, _ := procOpenClipboard.Call(0)
		if r != 0 {
			return true
		}
		if i+1 < tries {
			time.Sleep(pause)
		}
	}
	return false
}
