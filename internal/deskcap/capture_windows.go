//go:build windows

package deskcap

import (
	"errors"
	"image"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32                     = windows.NewLazySystemDLL("user32.dll")
	gdi32                      = windows.NewLazySystemDLL("gdi32.dll")
	procGetDC                  = user32.NewProc("GetDC")
	procReleaseDC              = user32.NewProc("ReleaseDC")
	procGetSystemMetrics       = user32.NewProc("GetSystemMetrics")
	procGetCursorInfo          = user32.NewProc("GetCursorInfo")
	procLoadCursor             = user32.NewProc("LoadCursorW")
	procCreateCompatibleDC     = gdi32.NewProc("CreateCompatibleDC")
	procCreateCompatibleBitmap = gdi32.NewProc("CreateCompatibleBitmap")
	procSelectObject           = gdi32.NewProc("SelectObject")
	procBitBlt                 = gdi32.NewProc("BitBlt")
	procGetDIBits              = gdi32.NewProc("GetDIBits")
	procDeleteDC               = gdi32.NewProc("DeleteDC")
	procDeleteObject           = gdi32.NewProc("DeleteObject")
	procDrawIconEx             = user32.NewProc("DrawIconEx")
	procGetIconInfo            = user32.NewProc("GetIconInfo")
	procStretchBlt             = gdi32.NewProc("StretchBlt")
	procSetStretchBltMode      = gdi32.NewProc("SetStretchBltMode")
	procSetDpiCtx              = user32.NewProc("SetProcessDpiAwarenessContext")
)

const (
	smCXScreen        = 0
	smCYScreen        = 1
	smXVirtualScreen  = 76
	smYVirtualScreen  = 77
	smCXVirtualScreen = 78
	smCYVirtualScreen = 79
	srccopy           = 0x00CC0020
	captureblt        = 0x40000000
	cursorShowing     = 0x00000001
	diNormal          = 0x0003
	// COLORONCOLOR drops extra source pixels instead of filtering them.
	// It is the fast scale remote desktops use when the picture has to
	// stay ahead of the pointer. A box filter in Go was missing frames.
	stretchColorOnColor = 3
)

// skipCursor keeps the pointer out of a frame that will receive it as its own layer.
var skipCursor bool

type bitmapInfoHeader struct {
	Size          uint32
	Width         int32
	Height        int32
	Planes        uint16
	BitCount      uint16
	Compression   uint32
	SizeImage     uint32
	XPelsPerMeter int32
	YPelsPerMeter int32
	ClrUsed       uint32
	ClrImportant  uint32
}

type point struct {
	X int32
	Y int32
}

type cursorInfo struct {
	CbSize  uint32
	Flags   uint32
	HCursor uintptr
	Pt      point
}

// coord keeps a negative virtual-screen origin sign-extended. A plain
// uintptr conversion zero-extends and BitBlt then copies empty pixels.
func coord(v int32) uintptr {
	return uintptr(int64(v))
}

func metric(n int) int32 {
	v, _, _ := procGetSystemMetrics.Call(uintptr(n))
	return int32(v)
}

// preferPhysicalPixels asks Windows for the real desktop size before DXGI
// starts. A factory opened earlier sees a smaller, virtualized desktop while
// the cursor still uses the real size, so the arrow lands in the wrong place.
func preferPhysicalPixels() {
	if procSetDpiCtx.Find() != nil {
		return
	}
	// DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 is -4.
	procSetDpiCtx.Call(^uintptr(3))
}

// grab copies the virtual desktop (every monitor) with GDI. No picker.
func grab() (image.Image, error) {
	return grabFor(0, 0)
}

// grabFor copies the virtual desktop and, when it is larger than maxW by maxH,
// scales it in GDI. Reading a 4K bitmap into Go and shrinking it there was
// slower than the frame interval, so the picture stepped instead of moving.
func grabFor(maxW, maxH int) (image.Image, error) {
	x := metric(smXVirtualScreen)
	y := metric(smYVirtualScreen)
	w := metric(smCXVirtualScreen)
	h := metric(smCYVirtualScreen)
	if w <= 0 || h <= 0 {
		x, y = 0, 0
		w = metric(smCXScreen)
		h = metric(smCYScreen)
	}
	if w <= 0 || h <= 0 || w > 16384 || h > 16384 {
		return nil, ErrUnavailable
	}
	hdc, _, _ := procGetDC.Call(0)
	if hdc == 0 {
		return nil, errors.New("desktop capture failed")
	}
	defer procReleaseDC.Call(0, hdc)

	mem, _, _ := procCreateCompatibleDC.Call(hdc)
	if mem == 0 {
		return nil, errors.New("desktop capture failed")
	}
	defer procDeleteDC.Call(mem)

	bmp, _, _ := procCreateCompatibleBitmap.Call(hdc, uintptr(w), uintptr(h))
	if bmp == 0 {
		return nil, errors.New("desktop capture failed")
	}
	defer procDeleteObject.Call(bmp)

	old, _, _ := procSelectObject.Call(mem, bmp)
	defer procSelectObject.Call(mem, old)

	ok, _, _ := procBitBlt.Call(mem, 0, 0, uintptr(w), uintptr(h), hdc, coord(x), coord(y), srccopy|captureblt)
	if ok == 0 {
		return nil, errors.New("desktop capture failed")
	}
	if !skipCursor {
		drawCursor(mem, x, y)
	}

	outDC, outBmp := mem, bmp
	outW, outH := w, h
	if maxW > 0 && maxH > 0 {
		tw, th := frameSize(int(w), int(h), maxW, maxH)
		if tw > 0 && th > 0 && (tw != int(w) || th != int(h)) {
			smallDC, _, _ := procCreateCompatibleDC.Call(hdc)
			smallBmp, _, _ := procCreateCompatibleBitmap.Call(hdc, uintptr(tw), uintptr(th))
			if smallDC != 0 {
				defer procDeleteDC.Call(smallDC)
			}
			if smallBmp != 0 {
				defer procDeleteObject.Call(smallBmp)
			}
			if smallDC != 0 && smallBmp != 0 {
				prev, _, _ := procSelectObject.Call(smallDC, smallBmp)
				_, _, _ = procSetStretchBltMode.Call(smallDC, stretchColorOnColor)
				scaled, _, _ := procStretchBlt.Call(smallDC, 0, 0, uintptr(tw), uintptr(th), mem, 0, 0, uintptr(w), uintptr(h), srccopy)
				_, _, _ = procSelectObject.Call(smallDC, prev)
				if scaled != 0 {
					outDC, outBmp = smallDC, smallBmp
					outW, outH = int32(tw), int32(th)
				}
			}
		}
	}
	return readBitmap(outDC, outBmp, outW, outH)
}

func readBitmap(mem, bmp uintptr, w, h int32) (image.Image, error) {
	stride := ((int(w)*32 + 31) / 32) * 4
	buf := make([]byte, stride*int(h))
	hdr := bitmapInfoHeader{
		Size:     uint32(unsafe.Sizeof(bitmapInfoHeader{})),
		Width:    w,
		Height:   -h,
		Planes:   1,
		BitCount: 32,
	}
	_, _, _ = procGetDIBits.Call(mem, bmp, 0, uintptr(h), 0, uintptr(unsafe.Pointer(&hdr)), 0)
	hdr.Size = uint32(unsafe.Sizeof(bitmapInfoHeader{}))
	hdr.Width = w
	hdr.Height = -h
	hdr.Planes = 1
	hdr.BitCount = 32
	hdr.Compression = 0
	got, _, _ := procGetDIBits.Call(mem, bmp, 0, uintptr(h), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&hdr)), 0)
	if got == 0 {
		return nil, errors.New("desktop capture failed")
	}
	img := image.NewRGBA(image.Rect(0, 0, int(w), int(h)))
	for row := 0; row < int(h); row++ {
		src := buf[row*stride : row*stride+int(w)*4]
		for col := 0; col < int(w); col++ {
			i := col * 4
			o := img.PixOffset(col, row)
			img.Pix[o] = src[i+2]
			img.Pix[o+1] = src[i+1]
			img.Pix[o+2] = src[i]
			img.Pix[o+3] = 255
		}
	}
	return img, nil
}

func arrowCursor(h uintptr) bool {
	if h == 0 {
		return false
	}
	stock, _, _ := procLoadCursor.Call(0, 32512) // IDC_ARROW
	if stock != 0 && h == stock {
		return true
	}
	var icon iconInfo
	got, _, _ := procGetIconInfo.Call(h, uintptr(unsafe.Pointer(&icon)))
	if got == 0 {
		return false
	}
	if icon.hbmMask != 0 {
		procDeleteObject.Call(icon.hbmMask)
	}
	if icon.hbmColor != 0 {
		procDeleteObject.Call(icon.hbmColor)
	}
	// The ordinary arrow's tip is the corner. A text beam or a hand is not.
	return icon.xHotspot <= 3 && icon.yHotspot <= 3
}

func drawCursor(mem uintptr, originX, originY int32) {
	info := cursorInfo{CbSize: uint32(unsafe.Sizeof(cursorInfo{}))}
	ok, _, _ := procGetCursorInfo.Call(uintptr(unsafe.Pointer(&info)))
	showing := ok != 0 && info.Flags&cursorShowing != 0 && info.HCursor != 0
	if !showing || !BakePointer(PointerMode(), true, arrowCursor(info.HCursor)) {
		return
	}
	dx := info.Pt.X - originX
	dy := info.Pt.Y - originY
	var icon iconInfo
	if ok, _, _ := procGetIconInfo.Call(info.HCursor, uintptr(unsafe.Pointer(&icon))); ok != 0 {
		dx -= icon.xHotspot
		dy -= icon.yHotspot
		if icon.hbmMask != 0 {
			procDeleteObject.Call(icon.hbmMask)
		}
		if icon.hbmColor != 0 {
			procDeleteObject.Call(icon.hbmColor)
		}
	}
	_, _, _ = procDrawIconEx.Call(mem, coord(dx), coord(dy), info.HCursor, 0, 0, 0, 0, diNormal)
}

type iconInfo struct {
	fIcon    int32
	xHotspot int32
	yHotspot int32
	hbmMask  uintptr
	hbmColor uintptr
}
