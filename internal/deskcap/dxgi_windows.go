//go:build windows

package deskcap

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	dxgiDLL               = windows.NewLazySystemDLL("dxgi.dll")
	d3d11DLL              = windows.NewLazySystemDLL("d3d11.dll")
	procCreateFactory1    = dxgiDLL.NewProc("CreateDXGIFactory1")
	procD3D11CreateDevice = d3d11DLL.NewProc("D3D11CreateDevice")
	gdiDIB                = windows.NewLazySystemDLL("gdi32.dll")
	procCreateDIBSection  = gdiDIB.NewProc("CreateDIBSection")
	procStretch           = gdiDIB.NewProc("StretchBlt")
	procSetStretch        = gdiDIB.NewProc("SetStretchBltMode")
	procCreateDC          = gdiDIB.NewProc("CreateCompatibleDC")
	procSelect            = gdiDIB.NewProc("SelectObject")
	procDeleteDC2         = gdiDIB.NewProc("DeleteDC")
	procDeleteObj         = gdiDIB.NewProc("DeleteObject")
	procGetObject         = gdiDIB.NewProc("GetObjectW")
	procGdiFlush          = gdiDIB.NewProc("GdiFlush")
	procGetDC2            = windows.NewLazySystemDLL("user32.dll").NewProc("GetDC")
	procReleaseDC2        = windows.NewLazySystemDLL("user32.dll").NewProc("ReleaseDC")
)

var (
	iidFactory1 = guid(0x770aae78, 0xf26f, 0x4dba, 0xa8, 0x29, 0x25, 0x3c, 0x83, 0xd1, 0xb3, 0x87)
	iidOutput1  = guid(0x00cddea8, 0x939b, 0x4b83, 0xa3, 0x40, 0xa6, 0x85, 0x22, 0x66, 0x66, 0xcc)
	iidTex2D    = guid(0x6f15aaf2, 0xd208, 0x4e89, 0x9a, 0xb4, 0x48, 0x95, 0x35, 0xd3, 0x4f, 0x9c)
)

const (
	dxgiTimeout   = 0x887A0027
	dxgiLost      = 0x887A0026
	fmtBGRA       = 87
	usageStaging  = 3
	cpuRead       = 0x20000
	bgraSupport   = 0x20
	d3dSDK        = 7
	slotEnumAd1   = 12
	slotEnumOut   = 7
	slotOutDesc   = 7
	slotDup       = 22
	slotAcquire   = 8
	slotDirty     = 9
	slotMoves     = 10
	slotPointer   = 11
	slotReleaseFr = 14
	slotCreateTex = 5
	slotMap       = 14
	slotUnmap     = 15
	slotCopy      = 47
	stretchFast   = 3
	srcCopy       = 0x00CC0020
)

type rectI struct {
	left, top, right, bottom int32
}

type dxOut struct {
	dup   uintptr
	stage uintptr
	w, h  int
	left  int
	top   int
}

type dxSession struct {
	device    uintptr
	ctx       uintptr
	outs      []dxOut
	virt      *dib
	scaled    *dib
	scratch   *dib
	primed    bool
	png       []byte
	hotX      int
	hotY      int
	cw        int
	ch        int
	curSeen   bool
	curX      int32
	curY      int32
	curHandle uintptr
	curFlags  uint32
}

type dib struct {
	w, h, stride int
	dc, bmp, old uintptr
	bits         unsafe.Pointer
}

func newDXSession() (*dxSession, error) {
	preferPhysicalPixels()
	if err := startupMedia(); err != nil {
		return nil, err
	}
	var factory uintptr
	hr, _, _ := procCreateFactory1.Call(uintptr(unsafe.Pointer(&iidFactory1)), uintptr(unsafe.Pointer(&factory)))
	if int32(hr) < 0 || factory == 0 {
		return nil, fmt.Errorf("dxgi 0x%x", uint32(hr))
	}
	defer release(factory)
	var adapter uintptr
	hr = call(factory, slotEnumAd1, 0, uintptr(unsafe.Pointer(&adapter)))
	if int32(hr) < 0 || adapter == 0 {
		return nil, fmt.Errorf("adapter 0x%x", uint32(hr))
	}
	defer release(adapter)
	var device, ctx uintptr
	flags := uintptr(bgraSupport)
	hr, _, _ = procD3D11CreateDevice.Call(adapter, 0, 0, flags, 0, 0, d3dSDK, uintptr(unsafe.Pointer(&device)), 0, uintptr(unsafe.Pointer(&ctx)))
	if int32(hr) < 0 || device == 0 || ctx == 0 {
		release(device)
		release(ctx)
		return nil, fmt.Errorf("d3d11 0x%x", uint32(hr))
	}
	s := &dxSession{device: device, ctx: ctx}
	for i := 0; ; i++ {
		var output uintptr
		hr = call(adapter, slotEnumOut, uintptr(i), uintptr(unsafe.Pointer(&output)))
		if int32(hr) < 0 || output == 0 {
			break
		}
		out1, err := query(output, &iidOutput1)
		release(output)
		if err != nil {
			continue
		}
		var desc struct {
			name     [32]uint16
			left     int32
			top      int32
			right    int32
			bottom   int32
			attached int32
			rotation uint32
			monitor  uintptr
		}
		call(out1, slotOutDesc, uintptr(unsafe.Pointer(&desc)))
		if desc.attached == 0 || desc.rotation > 1 {
			release(out1)
			continue
		}
		w := int(desc.right - desc.left)
		h := int(desc.bottom - desc.top)
		if w < 2 || h < 2 {
			release(out1)
			continue
		}
		var dup uintptr
		hr = call(out1, slotDup, device, uintptr(unsafe.Pointer(&dup)))
		release(out1)
		if int32(hr) < 0 || dup == 0 {
			continue
		}
		stage, err := stagingTex(device, w, h)
		if err != nil {
			release(dup)
			continue
		}
		s.outs = append(s.outs, dxOut{dup: dup, stage: stage, w: w, h: h, left: int(desc.left), top: int(desc.top)})
	}
	if len(s.outs) == 0 {
		s.close()
		return nil, fmt.Errorf("desktop duplication is unavailable")
	}
	return s, nil
}

func (s *dxSession) close() {
	if s == nil {
		return
	}
	for _, o := range s.outs {
		release(o.dup)
		release(o.stage)
	}
	s.outs = nil
	if s.virt != nil {
		s.virt.close()
	}
	if s.scaled != nil {
		s.scaled.close()
	}
	if s.scratch != nil {
		s.scratch.close()
	}
	release(s.ctx)
	release(s.device)
	s.ctx, s.device = 0, 0
}

func stagingTex(device uintptr, w, h int) (uintptr, error) {
	desc := struct {
		w, h, mips, array, format uint32
		count, quality            uint32
		usage, bind, cpu, misc    uint32
	}{
		w: uint32(w), h: uint32(h), mips: 1, array: 1, format: fmtBGRA,
		count: 1, usage: usageStaging, cpu: cpuRead,
	}
	var tex uintptr
	hr := call(device, slotCreateTex, uintptr(unsafe.Pointer(&desc)), 0, uintptr(unsafe.Pointer(&tex)))
	if int32(hr) < 0 || tex == 0 {
		return 0, fmt.Errorf("staging 0x%x", uint32(hr))
	}
	return tex, nil
}

// snap copies dirty desktop regions into a scaled buffer.
// A false dirty means the picture is unchanged.
func (s *dxSession) snap(maxW, maxH int) (pix []byte, stride, w, h int, dirty bool, err error) {
	if err = s.ensure(); err != nil {
		return nil, 0, 0, 0, false, err
	}
	if !s.primed {
		if err = s.prime(); err != nil {
			return nil, 0, 0, 0, false, err
		}
		dirty = true
	}
	lost := false
	var boxes []rectI
	for i := range s.outs {
		more, accessLost := s.poll(&s.outs[i])
		if accessLost {
			lost = true
		}
		boxes = append(boxes, more...)
	}
	if lost {
		return nil, 0, 0, 0, false, fmt.Errorf("duplication access lost")
	}
	tw, th := evenSize(s.virt.w, s.virt.h, maxW, maxH)
	if s.scaled == nil || s.scaled.w != tw || s.scaled.h != th {
		if s.scaled != nil {
			s.scaled.close()
		}
		s.scaled, err = newDIB(tw, th)
		if err != nil {
			return nil, 0, 0, 0, false, err
		}
		dirty = true
	}
	if len(boxes) > 0 {
		dirty = true
	}
	if dirty {
		// Scale the whole desktop. Stretching each dirty rectangle on its
		// own leaves a seam of the previous picture between them.
		stretch(s.scaled, 0, 0, s.scaled.w, s.scaled.h, s.virt, 0, 0, s.virt.w, s.virt.h)
	}
	if !dirty {
		return nil, 0, s.scaled.w, s.scaled.h, false, nil
	}
	return s.scaled.pix(), s.scaled.stride, s.scaled.w, s.scaled.h, true, nil
}

func (s *dxSession) ensure() error {
	if s.virt != nil {
		return nil
	}
	x := int(metric(smXVirtualScreen))
	y := int(metric(smYVirtualScreen))
	w := int(metric(smCXVirtualScreen))
	h := int(metric(smCYVirtualScreen))
	if w < 2 || h < 2 {
		w = int(metric(smCXScreen))
		h = int(metric(smCYScreen))
		x, y = 0, 0
	}
	d, err := newDIB(w, h)
	if err != nil {
		return err
	}
	s.virt = d
	_ = x
	_ = y
	return nil
}

func (s *dxSession) prime() error {
	skipCursor = true
	defer func() { skipCursor = false }()
	img, err := grab()
	if err != nil {
		return err
	}
	rgba, ok := img.(*image.RGBA)
	if !ok {
		return fmt.Errorf("desktop image")
	}
	if s.virt.w != rgba.Rect.Dx() || s.virt.h != rgba.Rect.Dy() {
		s.virt.close()
		d, err := newDIB(rgba.Rect.Dx(), rgba.Rect.Dy())
		if err != nil {
			return err
		}
		s.virt = d
	}
	dst := s.virt.pix()
	for y := 0; y < s.virt.h; y++ {
		row := dst[y*s.virt.stride:]
		src := rgba.Pix[y*rgba.Stride:]
		for x := 0; x < s.virt.w; x++ {
			row[x*4] = src[x*4+2]
			row[x*4+1] = src[x*4+1]
			row[x*4+2] = src[x*4]
			row[x*4+3] = 255
		}
	}
	s.primed = true
	return nil
}

func (s *dxSession) poll(o *dxOut) ([]rectI, bool) {
	var info struct {
		present, mouse int64
		frames         uint32
		coalesced      int32
		masked         int32
		x, y           int32
		visible        int32
		metaBytes      uint32
		shapeBytes     uint32
	}
	var resource uintptr
	hr := call(o.dup, slotAcquire, 0, uintptr(unsafe.Pointer(&info)), uintptr(unsafe.Pointer(&resource)))
	if uint32(hr) == dxgiTimeout {
		return nil, false
	}
	if uint32(hr) == dxgiLost || int32(hr) < 0 {
		return nil, true
	}
	defer call(o.dup, slotReleaseFr)
	defer release(resource)
	s.readPointer(o, info.shapeBytes)
	rects := readDirty(o.dup, info.metaBytes)
	moves := readMoves(o.dup, info.metaBytes)
	// A scroll is often one move plus a thin dirty strip. Copying only that
	// strip leaves the previous page on screen. The staging texture is the
	// finished desktop, so any reported change replaces the whole output.
	if len(rects) == 0 && len(moves) == 0 {
		return nil, false
	}
	tex, err := query(resource, &iidTex2D)
	if err != nil {
		return nil, false
	}
	defer release(tex)
	call(s.ctx, slotCopy, o.stage, tex)
	var mapped struct {
		data  uintptr
		pitch uint32
		depth uint32
	}
	hr = call(s.ctx, slotMap, o.stage, 0, 1, 0, uintptr(unsafe.Pointer(&mapped)))
	if int32(hr) < 0 || mapped.data == 0 {
		return nil, false
	}
	defer call(s.ctx, slotUnmap, o.stage, 0)
	srcPitch := int(mapped.pitch)
	src := unsafe.Slice((*byte)(unsafe.Pointer(mapped.data)), srcPitch*o.h)
	if !s.aligned() {
		box := s.blitOutput(o, src, srcPitch)
		if box.right <= box.left || box.bottom <= box.top {
			return nil, false
		}
		return []rectI{box}, false
	}
	ox := o.left - int(metric(smXVirtualScreen))
	oy := o.top - int(metric(smYVirtualScreen))
	box := copyDesktop(s.virt.pix(), s.virt.stride, s.virt.w, s.virt.h, ox, oy, src, srcPitch, o.w, o.h)
	if box.right <= box.left || box.bottom <= box.top {
		return nil, false
	}
	return []rectI{box}, false
}

func (s *dxSession) readPointer(o *dxOut, size uint32) {
	if size == 0 || size > 1<<20 {
		return
	}
	buf := make([]byte, size)
	var need uint32
	var shape struct {
		kind, w, h, pitch uint32
		hotX, hotY        int32
	}
	hr := call(o.dup, slotPointer, uintptr(size), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&need)), uintptr(unsafe.Pointer(&shape)))
	if int32(hr) < 0 || shape.w == 0 || shape.h == 0 || shape.w > 256 || shape.h > 256 {
		return
	}
	img := pointerImage(buf, shape.kind, int(shape.w), int(shape.h), int(shape.pitch))
	if img == nil {
		return
	}
	var packed bytes.Buffer
	if png.Encode(&packed, img) != nil {
		return
	}
	s.png = packed.Bytes()
	s.cw, s.ch = img.Bounds().Dx(), img.Bounds().Dy()
	s.hotX, s.hotY = int(shape.hotX), int(shape.hotY)
}

// copyDesktop writes one monitor's current pixels into the virtual screen.
// Every byte comes from the new frame, including the part a scroll merely moved.
func copyDesktop(dst []byte, dstStride, dstW, dstH, ox, oy int, src []byte, srcPitch, sw, sh int) rectI {
	if sw < 1 || sh < 1 || dstW < 1 || dstH < 1 || len(dst) == 0 || len(src) == 0 {
		return rectI{}
	}
	x0, y0 := ox, oy
	x1, y1 := ox+sw, oy+sh
	if x0 < 0 {
		x0 = 0
	}
	if y0 < 0 {
		y0 = 0
	}
	if x1 > dstW {
		x1 = dstW
	}
	if y1 > dstH {
		y1 = dstH
	}
	if x1 <= x0 || y1 <= y0 {
		return rectI{}
	}
	for row := 0; row < sh; row++ {
		y := oy + row
		if y < 0 || y >= dstH {
			continue
		}
		sx := 0
		dx := ox
		if dx < 0 {
			sx = -dx
			dx = 0
		}
		if sx >= sw || dx >= dstW {
			continue
		}
		n := sw - sx
		if dx+n > dstW {
			n = dstW - dx
		}
		from := row*srcPitch + sx*4
		to := y*dstStride + dx*4
		if n < 1 || from < 0 || to < 0 || from+n*4 > len(src) || to+n*4 > len(dst) {
			continue
		}
		copy(dst[to:to+n*4], src[from:from+n*4])
	}
	return rectI{int32(x0), int32(y0), int32(x1), int32(y1)}
}

type moveRect struct{ sx, sy, l, t, r, b int32 }

func readDirty(dup uintptr, meta uint32) []rectI {
	if meta == 0 {
		meta = 4096
	}
	if meta > 1<<20 {
		meta = 1 << 20
	}
	buf := make([]rectI, meta/16+1)
	var need uint32
	hr := call(dup, slotDirty, uintptr(len(buf)*16), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&need)))
	if int32(hr) < 0 || need < 16 {
		return nil
	}
	return buf[:need/16]
}

func readMoves(dup uintptr, meta uint32) []moveRect {
	if meta == 0 {
		return nil
	}
	buf := make([]moveRect, 32)
	var need uint32
	hr := call(dup, slotMoves, uintptr(len(buf)*int(unsafe.Sizeof(moveRect{}))), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&need)))
	if int32(hr) < 0 || need < 24 {
		return nil
	}
	n := int(need) / int(unsafe.Sizeof(moveRect{}))
	if n > len(buf) {
		n = len(buf)
	}
	return buf[:n]
}

func pointerImage(buf []byte, kind uint32, w, h, pitch int) *image.NRGBA {
	if w <= 0 || h <= 0 {
		return nil
	}
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	switch kind {
	case 2, 4: // color, masked color
		if pitch < w*4 {
			return nil
		}
		for y := 0; y < h; y++ {
			if (y+1)*pitch > len(buf) {
				break
			}
			row := buf[y*pitch:]
			for x := 0; x < w; x++ {
				i := dst.PixOffset(x, y)
				dst.Pix[i] = row[x*4+2]
				dst.Pix[i+1] = row[x*4+1]
				dst.Pix[i+2] = row[x*4]
				dst.Pix[i+3] = row[x*4+3]
			}
		}
	case 1: // AND mask then XOR mask, height is stored as the XOR height
		maskH := h
		rowBytes := (w + 7) / 8
		if pitch < rowBytes {
			pitch = rowBytes
		}
		xorAt := pitch * maskH
		for y := 0; y < maskH; y++ {
			for x := 0; x < w; x++ {
				and := byte(0)
				xor := byte(0)
				ai := y*pitch + x/8
				xi := xorAt + y*pitch + x/8
				if ai < len(buf) {
					and = (buf[ai] >> (7 - (x % 8))) & 1
				}
				if xi < len(buf) {
					xor = (buf[xi] >> (7 - (x % 8))) & 1
				}
				i := dst.PixOffset(x, y)
				if and == 0 && xor == 1 {
					dst.Pix[i], dst.Pix[i+1], dst.Pix[i+2], dst.Pix[i+3] = 255, 255, 255, 255
				} else if and == 0 && xor == 0 {
					dst.Pix[i+3] = 255
				} else if and == 1 && xor == 1 {
					dst.Pix[i], dst.Pix[i+1], dst.Pix[i+2], dst.Pix[i+3] = 0, 0, 0, 255
				}
			}
		}
	default:
		return nil
	}
	return dst
}

func newDIB(w, h int) (*dib, error) {
	hdc, _, _ := procGetDC2.Call(0)
	if hdc == 0 {
		return nil, fmt.Errorf("desktop dc")
	}
	defer procReleaseDC2.Call(0, hdc)
	hdr := bitmapInfoHeader{
		Size:     uint32(unsafe.Sizeof(bitmapInfoHeader{})),
		Width:    int32(w),
		Height:   int32(-h),
		Planes:   1,
		BitCount: 32,
	}
	var bits unsafe.Pointer
	bmp, _, _ := procCreateDIBSection.Call(hdc, uintptr(unsafe.Pointer(&hdr)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if bmp == 0 || bits == nil {
		return nil, fmt.Errorf("dib")
	}
	dc, _, _ := procCreateDC.Call(hdc)
	if dc == 0 {
		procDeleteObj.Call(bmp)
		return nil, fmt.Errorf("memory dc")
	}
	old, _, _ := procSelect.Call(dc, bmp)
	_, _, _ = procSetStretch.Call(dc, stretchFast)
	stride := ((w*32 + 31) / 32) * 4
	return &dib{w: w, h: h, stride: stride, dc: dc, bmp: bmp, old: old, bits: bits}, nil
}

// noteCursor reports whether the system pointer changed since the last frame.
func (s *dxSession) noteCursor() bool {
	if s == nil {
		return false
	}
	info := cursorInfo{CbSize: uint32(unsafe.Sizeof(cursorInfo{}))}
	ok, _, _ := procGetCursorInfo.Call(uintptr(unsafe.Pointer(&info)))
	if ok == 0 {
		return false
	}
	moved := !s.curSeen || info.Pt.X != s.curX || info.Pt.Y != s.curY || info.HCursor != s.curHandle || info.Flags != s.curFlags
	s.curSeen = true
	s.curX, s.curY = info.Pt.X, info.Pt.Y
	s.curHandle = info.HCursor
	s.curFlags = info.Flags
	return moved
}

// cursorPatch is the exact pixels under the pointer. Putting them back after
// the encode keeps the pointer from being baked into the next frame.
type cursorPatch struct {
	x, y, w, h int
	pix        []byte
}

// stampCursor draws the system pointer onto the picture that is about to be
// encoded. unstampCursor copies those pixels back. Stretching that spot
// again smears the previous picture into the frame.
func (s *dxSession) stampCursor() cursorPatch {
	if s == nil || s.scaled == nil || s.scaled.dc == 0 || s.virt == nil || s.virt.w < 1 || s.virt.h < 1 {
		return cursorPatch{}
	}
	info := cursorInfo{CbSize: uint32(unsafe.Sizeof(cursorInfo{}))}
	ok, _, _ := procGetCursorInfo.Call(uintptr(unsafe.Pointer(&info)))
	showing := ok != 0 && info.Flags&cursorShowing != 0 && info.HCursor != 0
	if !showing || !BakePointer(PointerMode(), true, arrowCursor(info.HCursor)) {
		return cursorPatch{}
	}
	px := int(info.Pt.X) - int(metric(smXVirtualScreen))
	py := int(info.Pt.Y) - int(metric(smYVirtualScreen))
	sx := px * s.scaled.w / s.virt.w
	sy := py * s.scaled.h / s.virt.h
	hotX, hotY := s.hotX, s.hotY
	cw, ch := s.cw, s.ch
	var icon iconInfo
	if got, _, _ := procGetIconInfo.Call(info.HCursor, uintptr(unsafe.Pointer(&icon))); got != 0 {
		if cw < 1 {
			hotX = int(icon.xHotspot)
			hotY = int(icon.yHotspot)
		}
		iw, ih := iconSize(icon.hbmColor)
		if iw < 1 {
			iw, ih = iconSize(icon.hbmMask)
			if iw > 0 && ih >= iw*2 {
				ih /= 2
			}
		}
		if iw > cw {
			cw = iw
		}
		if ih > ch {
			ch = ih
		}
		if icon.hbmMask != 0 {
			procDeleteObject.Call(icon.hbmMask)
		}
		if icon.hbmColor != 0 {
			procDeleteObject.Call(icon.hbmColor)
		}
	}
	dw := scaleCursor(cw, s.scaled.w, s.virt.w)
	dh := scaleCursor(ch, s.scaled.h, s.virt.h)
	if dw < 1 {
		dw = 32
	}
	if dh < 1 {
		dh = 32
	}
	hx := scaleCursor(hotX, s.scaled.w, s.virt.w)
	hy := scaleCursor(hotY, s.scaled.h, s.virt.h)
	left := sx - hx
	top := sy - hy
	patch := savePatch(s.scaled, left-24, top-24, dw+48, dh+48)
	_, _, _ = procDrawIconEx.Call(s.scaled.dc, coord(int32(left)), coord(int32(top)), info.HCursor, uintptr(dw), uintptr(dh), 0, 0, diNormal)
	flushGDI()
	return patch
}

func flushGDI() {
	procGdiFlush.Call()
}

func (s *dxSession) unstampCursor(patch cursorPatch) {
	restorePatch(s.scaled, patch)
}

func iconSize(bmp uintptr) (int, int) {
	if bmp == 0 {
		return 0, 0
	}
	var bm struct {
		typ        int32
		width      int32
		height     int32
		widthBytes int32
		planes     uint16
		bitCount   uint16
		bits       uintptr
	}
	n, _, _ := procGetObject.Call(bmp, unsafe.Sizeof(bm), uintptr(unsafe.Pointer(&bm)))
	if n == 0 || bm.width < 1 || bm.height < 1 {
		return 0, 0
	}
	return int(bm.width), int(bm.height)
}

func savePatch(d *dib, x, y, w, h int) cursorPatch {
	if d == nil || d.bits == nil || w < 1 || h < 1 {
		return cursorPatch{}
	}
	if x < 0 {
		w += x
		x = 0
	}
	if y < 0 {
		h += y
		y = 0
	}
	if x >= d.w || y >= d.h {
		return cursorPatch{}
	}
	if x+w > d.w {
		w = d.w - x
	}
	if y+h > d.h {
		h = d.h - y
	}
	if w < 1 || h < 1 {
		return cursorPatch{}
	}
	src := d.pix()
	pix := make([]byte, h*w*4)
	for row := 0; row < h; row++ {
		from := (y+row)*d.stride + x*4
		copy(pix[row*w*4:(row+1)*w*4], src[from:from+w*4])
	}
	return cursorPatch{x: x, y: y, w: w, h: h, pix: pix}
}

func restorePatch(d *dib, patch cursorPatch) {
	if d == nil || d.bits == nil || patch.w < 1 || patch.h < 1 || len(patch.pix) < patch.w*patch.h*4 {
		return
	}
	dst := d.pix()
	for row := 0; row < patch.h; row++ {
		to := (patch.y+row)*d.stride + patch.x*4
		copy(dst[to:to+patch.w*4], patch.pix[row*patch.w*4:(row+1)*patch.w*4])
	}
}

func (d *dib) pix() []byte {
	if d == nil || d.bits == nil {
		return nil
	}
	return unsafe.Slice((*byte)(d.bits), d.stride*d.h)
}

func (d *dib) close() {
	if d == nil {
		return
	}
	if d.dc != 0 && d.old != 0 {
		procSelect.Call(d.dc, d.old)
	}
	if d.dc != 0 {
		procDeleteDC2.Call(d.dc)
	}
	if d.bmp != 0 {
		procDeleteObj.Call(d.bmp)
	}
}

func stretch(dst *dib, dx, dy, dw, dh int, src *dib, sx, sy, sw, sh int) {
	if dw < 1 || dh < 1 || sw < 1 || sh < 1 {
		return
	}
	_, _, _ = procStretch.Call(dst.dc, uintptr(dx), uintptr(dy), uintptr(dw), uintptr(dh), src.dc, uintptr(sx), uintptr(sy), uintptr(sw), uintptr(sh), srcCopy)
	// The pixels are read on the next line. Without a flush they can still be
	// the previous picture, which is the trail left behind while scrolling.
	flushGDI()
}

// bounds is the desktop rectangle DXGI reported. It can be smaller than the
// cursor's virtual screen when the process was not per-monitor aware yet.
func (s *dxSession) bounds() (minX, minY, w, h int) {
	if s == nil || len(s.outs) == 0 {
		return 0, 0, 0, 0
	}
	minX, minY = s.outs[0].left, s.outs[0].top
	maxX, maxY := minX, minY
	for _, o := range s.outs {
		if o.left < minX {
			minX = o.left
		}
		if o.top < minY {
			minY = o.top
		}
		if r := o.left + o.w; r > maxX {
			maxX = r
		}
		if b := o.top + o.h; b > maxY {
			maxY = b
		}
	}
	return minX, minY, maxX - minX, maxY - minY
}

// aligned reports that copied pixels and the cursor share one coordinate space.
func (s *dxSession) aligned() bool {
	if s == nil || s.virt == nil {
		return false
	}
	minX, minY, w, h := s.bounds()
	return w == s.virt.w && h == s.virt.h && minX == int(metric(smXVirtualScreen)) && minY == int(metric(smYVirtualScreen))
}

// blitOutput stretches one monitor into the cursor's virtual screen.
// A 1:1 copy would leave the picture in the corner and the arrow somewhere else.
func (s *dxSession) blitOutput(o *dxOut, src []byte, srcPitch int) rectI {
	minX, minY, bw, bh := s.bounds()
	dx, dy, dw, dh := scaleRect(o.left-minX, o.top-minY, o.w, o.h, bw, bh, s.virt.w, s.virt.h)
	if dw < 1 || dh < 1 {
		return rectI{}
	}
	if s.scratch == nil || s.scratch.w != o.w || s.scratch.h != o.h {
		if s.scratch != nil {
			s.scratch.close()
		}
		d, err := newDIB(o.w, o.h)
		if err != nil {
			s.scratch = nil
			return rectI{}
		}
		s.scratch = d
	}
	pix := s.scratch.pix()
	rowBytes := o.w * 4
	for row := 0; row < o.h; row++ {
		from := row * srcPitch
		if from+rowBytes > len(src) || row*s.scratch.stride+rowBytes > len(pix) {
			break
		}
		copy(pix[row*s.scratch.stride:row*s.scratch.stride+rowBytes], src[from:from+rowBytes])
	}
	stretch(s.virt, dx, dy, dw, dh, s.scratch, 0, 0, o.w, o.h)
	return rectI{int32(dx), int32(dy), int32(dx + dw), int32(dy + dh)}
}

// scaleRect maps a rectangle from one pixel space onto another, covering the
// whole destination when the source rectangle is the whole source.
func scaleRect(x, y, w, h, srcW, srcH, dstW, dstH int) (int, int, int, int) {
	if srcW < 1 || srcH < 1 || dstW < 1 || dstH < 1 || w < 1 || h < 1 {
		return 0, 0, 0, 0
	}
	x0 := x * dstW / srcW
	y0 := y * dstH / srcH
	x1 := (x + w) * dstW / srcW
	y1 := (y + h) * dstH / srcH
	if x0 < 0 {
		x0 = 0
	}
	if y0 < 0 {
		y0 = 0
	}
	if x1 > dstW {
		x1 = dstW
	}
	if y1 > dstH {
		y1 = dstH
	}
	if x1 <= x0 {
		x1 = x0 + 1
	}
	if y1 <= y0 {
		y1 = y0 + 1
	}
	if x1 > dstW {
		x1 = dstW
	}
	if y1 > dstH {
		y1 = dstH
	}
	return x0, y0, x1 - x0, y1 - y0
}

func evenSize(srcW, srcH, maxW, maxH int) (int, int) {
	w, h := frameSize(srcW, srcH, maxW, maxH)
	if w%2 == 1 {
		w--
	}
	if h%2 == 1 {
		h--
	}
	if w < 2 {
		w = 2
	}
	if h < 2 {
		h = 2
	}
	return w, h
}
