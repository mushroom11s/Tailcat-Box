//go:build windows

package screenwin

import (
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestCloseAllWithNoPopups(t *testing.T) {
	CloseAll()
}

func TestPopupHookLoads(t *testing.T) {
	if newWinHook == nil || newWinHook.vtbl == nil || newWinHook.vtbl.invoke == 0 || newWinHook.vtbl.query == 0 {
		t.Fatal("popup hook was not created")
	}
}

func TestQueryInterfaceReturnsTheHandler(t *testing.T) {
	obj := uintptr(unsafe.Pointer(newWinHook))
	var out uintptr
	hr := queryKnown(obj, uintptr(unsafe.Pointer(&iidNewWindow)), uintptr(unsafe.Pointer(&out)), &iidNewWindow)
	if hr != 0 || out != obj {
		t.Fatalf("handler iid hr=%x out=%x", hr, out)
	}
	out = 1
	hr = queryKnown(obj, uintptr(unsafe.Pointer(&iidUnknown)), uintptr(unsafe.Pointer(&out)), &iidNewWindow)
	if hr != 0 || out != obj {
		t.Fatalf("iunknown hr=%x out=%x", hr, out)
	}
	other := windows.GUID{Data1: 1}
	out = 1
	hr = queryKnown(obj, uintptr(unsafe.Pointer(&other)), uintptr(unsafe.Pointer(&out)), &iidNewWindow)
	if hr != eNoInterface || out != 0 {
		t.Fatalf("other iid hr=%x out=%x", hr, out)
	}
}

func TestOwnPopupLeavesWebPagesAlone(t *testing.T) {
	if !ownPopup("") || !ownPopup("about:blank") || !ownPopup(" about:blank ") {
		t.Fatal("blank popups should use the app window")
	}
	if ownPopup("https://github.com/mushroom11s/tailcat-box") {
		t.Fatal("web pages stay out of the app window")
	}
}
