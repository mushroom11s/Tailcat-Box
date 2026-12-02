//go:build windows

package deskcap

import (
	"bytes"
	"testing"
)

func TestCopyDesktopReplacesTheScrolledPage(t *testing.T) {
	const w, h = 4, 3
	dst := bytes.Repeat([]byte{1}, w*h*4)
	src := bytes.Repeat([]byte{9}, w*h*4)
	box := copyDesktop(dst, w*4, w, h, 0, 0, src, w*4, w, h)
	if box != (rectI{0, 0, w, h}) {
		t.Fatalf("box %+v", box)
	}
	for i, b := range dst {
		if b != 9 {
			t.Fatalf("pixel %d is %d", i, b)
		}
	}
	// A monitor that does not start at the desktop origin must stay put.
	// Sliding it would put the pointer on the wrong pixel.
	placed := make([]byte, 5*2*4)
	copyDesktop(placed, 5*4, 5, 2, 1, 0, []byte{2, 0, 0, 255}, 4, 1, 1)
	if placed[0] != 0 || placed[4] != 2 {
		t.Fatalf("origin moved: %v", placed[:8])
	}
}

func TestCursorPatchRestoresThePixels(t *testing.T) {
	d, err := newDIB(8, 8)
	if err != nil {
		t.Fatal(err)
	}
	defer d.close()
	pix := d.pix()
	pix[0], pix[1], pix[2] = 11, 22, 33
	patch := savePatch(d, 0, 0, 2, 2)
	pix[0], pix[1], pix[2] = 9, 9, 9
	restorePatch(d, patch)
	if pix[0] != 11 || pix[1] != 22 || pix[2] != 33 {
		t.Fatalf("pixels %d %d %d", pix[0], pix[1], pix[2])
	}
}
