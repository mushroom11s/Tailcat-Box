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
	procCreateCompatibleDC     = gdi32.NewProc("CreateCompatibleDC")
	procCreateCompatibleBitmap = gdi32.NewProc("CreateCompatibleBitmap")
	procSelectObject           = gdi32.NewProc("SelectObject")
	procBitBlt                 = gdi32.NewProc("BitBlt")
	procGetDIBits              = gdi32.NewProc("GetDIBits")
	procDeleteDC               = gdi32.NewProc("DeleteDC")
	procDeleteObject           = gdi32.NewProc("DeleteObject")
	procDrawIconEx             = user32.NewProc("DrawIconEx")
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
)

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

// grab copies the virtual desktop (every monitor) with GDI. No picker.
func grab() (image.Image, error) {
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
	drawCursor(mem, x, y)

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

func drawCursor(mem uintptr, originX, originY int32) {
	info := cursorInfo{CbSize: uint32(unsafe.Sizeof(cursorInfo{}))}
	ok, _, _ := procGetCursorInfo.Call(uintptr(unsafe.Pointer(&info)))
	if ok == 0 || info.Flags&cursorShowing == 0 || info.HCursor == 0 {
		return
	}
	dx := info.Pt.X - originX
	dy := info.Pt.Y - originY
	_, _, _ = procDrawIconEx.Call(mem, coord(dx), coord(dy), info.HCursor, 0, 0, 0, 0, diNormal)
}
