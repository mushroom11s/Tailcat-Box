//go:build windows

package screenwin

import "testing"

func TestPopupHookLoads(t *testing.T) {
	if newWinHook == nil || newWinHook.vtbl == nil || newWinHook.vtbl.invoke == 0 {
		t.Fatal("popup hook was not created")
	}
}
