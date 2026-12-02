//go:build windows

package deskcap

import (
	"unsafe"
)

// live is the DXGI + H.264 session for the host picture.
var live struct {
	dx   *dxSession
	enc  *h264Encoder
	jpeg bool
	ew   int
	eh   int
}

func resetLive() {
	live.jpeg = false
	forceKey = true
}

// Release drops the desktop duplication when a visit ends.
func Release() {
	grabMu.Lock()
	defer grabMu.Unlock()
	if live.dx != nil {
		live.dx.close()
		live.dx = nil
	}
	if live.enc != nil {
		live.enc.close()
		live.enc = nil
	}
	live.jpeg = false
	live.ew, live.eh = 0, 0
	SetPointerMode("")
}

// MotionPicture grabs with DXGI dirty rectangles and encodes H.264 on the
// GPU when Windows has a hardware encoder. JPEG is the fallback.
func MotionPicture(maxW, maxH int) (Picture, error) {
	grabMu.Lock()
	defer grabMu.Unlock()
	if live.jpeg {
		return jpegPicture(maxW, maxH)
	}
	if live.dx == nil {
		dx, err := newDXSession()
		if err != nil {
			live.jpeg = true
			return jpegPicture(maxW, maxH)
		}
		live.dx = dx
	}
	pix, stride, w, h, dirty, err := live.dx.snap(maxW, maxH)
	if err != nil {
		live.dx.close()
		live.dx = nil
		if live.enc != nil {
			live.enc.close()
			live.enc = nil
		}
		live.jpeg = true
		return jpegPicture(maxW, maxH)
	}
	pic := Picture{W: w, H: h}
	fillCursor(&pic)
	// DXGI never includes the hardware cursor. Older builds drew it into the
	// JPEG, which is why the pointer was visible. A still desktop does not
	// mark a dirty rectangle when only the pointer moves, so that move has
	// to produce a frame too.
	moved := live.dx.noteCursor()
	if (!dirty || len(pix) == 0) && !moved {
		return pic, nil
	}
	if len(pix) == 0 {
		if live.dx.scaled == nil {
			return pic, nil
		}
		pix = live.dx.scaled.pix()
		stride = live.dx.scaled.stride
		w, h = live.dx.scaled.w, live.dx.scaled.h
		pic.W, pic.H = w, h
	}
	if live.enc == nil || live.ew != w || live.eh != h {
		if live.enc != nil {
			live.enc.close()
		}
		enc, err := openH264(w, h, bitrateFor(w, h))
		if err != nil {
			live.jpeg = true
			return jpegPicture(maxW, maxH)
		}
		live.enc = enc
		live.ew, live.eh = w, h
		forceKey = true
	}
	key := forceKey
	nv12 := live.enc.nv12
	if len(nv12) < w*h*3/2 {
		nv12 = make([]byte, w*h*3/2)
		live.enc.nv12 = nv12
	}
	box := live.dx.stampCursor()
	bgraToNV12(pix, stride, w, h, nv12)
	live.dx.unstampCursor(box)
	data, desc, isKey, err := live.enc.encodeNV12(nv12, key)
	if err != nil || len(data) == 0 {
		live.enc.close()
		live.enc = nil
		live.jpeg = true
		return jpegPicture(maxW, maxH)
	}
	forceKey = false
	pic.Codec = "h264"
	pic.Name = live.enc.avc
	pic.Key = isKey
	pic.Data = data
	if isKey && len(desc) > 0 {
		pic.Desc = append([]byte(nil), desc...)
	}
	return pic, nil
}

func jpegPicture(maxW, maxH int) (Picture, error) {
	raw, err := motionJPEGLocked(maxW, maxH)
	if err != nil || len(raw) == 0 {
		return Picture{}, err
	}
	return Picture{Codec: "jpeg", Data: raw, W: maxW, H: maxH}, nil
}

func bitrateFor(w, h int) int {
	// 12 Mbps at 1080p. Desktop text needs more bits than a camera picture.
	b := w * h * 12_000_000 / (1920 * 1080)
	if b < 1_500_000 {
		b = 1_500_000
	}
	if b > 24_000_000 {
		b = 24_000_000
	}
	return b
}

func bgraToNV12(src []byte, stride, w, h int, dst []byte) {
	yPlane := dst[:w*h]
	uv := dst[w*h:]
	for y := 0; y < h; y++ {
		row := src[y*stride:]
		for x := 0; x < w; x++ {
			b := int(row[x*4])
			g := int(row[x*4+1])
			r := int(row[x*4+2])
			yy := (66*r + 129*g + 25*b + 128) >> 8
			yy += 16
			if yy > 255 {
				yy = 255
			} else if yy < 0 {
				yy = 0
			}
			yPlane[y*w+x] = byte(yy)
		}
	}
	for y := 0; y < h; y += 2 {
		row0 := src[y*stride:]
		row1 := row0
		if y+1 < h {
			row1 = src[(y+1)*stride:]
		}
		for x := 0; x < w; x += 2 {
			b, g, r := 0, 0, 0
			n := 0
			for _, row := range [][]byte{row0, row1} {
				for dx := 0; dx < 2 && x+dx < w; dx++ {
					i := (x + dx) * 4
					b += int(row[i])
					g += int(row[i+1])
					r += int(row[i+2])
					n++
				}
			}
			if n == 0 {
				continue
			}
			b, g, r = b/n, g/n, r/n
			u := ((-38*r - 74*g + 112*b + 128) >> 8) + 128
			v := ((112*r - 94*g - 18*b + 128) >> 8) + 128
			if u < 0 {
				u = 0
			} else if u > 255 {
				u = 255
			}
			if v < 0 {
				v = 0
			} else if v > 255 {
				v = 255
			}
			o := (y/2)*(w) + x
			if o+1 < len(uv) {
				uv[o] = byte(u)
				uv[o+1] = byte(v)
			}
		}
	}
}

var lastCursor uint64

func cursorSpaceW() int {
	if live.dx == nil {
		return 0
	}
	_, _, w, _ := live.dx.bounds()
	if w > 0 {
		return w
	}
	if live.dx.virt != nil {
		return live.dx.virt.w
	}
	return 0
}

func cursorSpaceH() int {
	if live.dx == nil {
		return 0
	}
	_, _, _, h := live.dx.bounds()
	if h > 0 {
		return h
	}
	if live.dx.virt != nil {
		return live.dx.virt.h
	}
	return 0
}

// scaleCursor puts the pointer bitmap into the same pixels as the picture.
// A 48px arrow on a 3200-wide desktop is smaller once that desktop is 2304 wide.
func scaleCursor(n, video, space int) int {
	if n == 0 || video < 1 || space < 1 || video == space {
		return n
	}
	v := (n*video + space/2) / space
	if n > 0 && v < 1 {
		return 1
	}
	if n < 0 && v > -1 {
		return -1
	}
	return v
}

func fillCursor(pic *Picture) {
	info := cursorInfo{CbSize: uint32(unsafe.Sizeof(cursorInfo{}))}
	ok, _, _ := procGetCursorInfo.Call(uintptr(unsafe.Pointer(&info)))
	if ok == 0 {
		return
	}
	vw := int(metric(smCXVirtualScreen))
	vh := int(metric(smCYVirtualScreen))
	vx := int(metric(smXVirtualScreen))
	vy := int(metric(smYVirtualScreen))
	if vw < 1 || vh < 1 {
		return
	}
	pic.CursorOn = true
	pic.CursorShowing = info.Flags&cursorShowing != 0
	pic.CursorArrow = pic.CursorShowing && arrowCursor(info.HCursor)
	// A hidden system cursor still has a handle. CursorShowing is the real flag.
	pic.CursorVisible = pic.CursorShowing || info.HCursor != 0
	pic.CursorX = float64(int(info.Pt.X)-vx) / float64(vw)
	pic.CursorY = float64(int(info.Pt.Y)-vy) / float64(vh)
	if live.dx == nil || len(live.dx.png) == 0 {
		return
	}
	pic.CursorW = scaleCursor(live.dx.cw, pic.W, cursorSpaceW())
	pic.CursorH = scaleCursor(live.dx.ch, pic.H, cursorSpaceH())
	pic.CursorHotX = scaleCursor(live.dx.hotX, pic.W, cursorSpaceW())
	pic.CursorHotY = scaleCursor(live.dx.hotY, pic.H, cursorSpaceH())
	// Every update carries the sprite. A position-only packet used to replace
	// the one that had the bitmap, and the guest then had nothing to draw.
	pic.CursorPNG = append([]byte(nil), live.dx.png...)
	sum := uint64(14695981039346656037)
	for i := 0; i < len(live.dx.png); i += 16 {
		sum ^= uint64(live.dx.png[i])
		sum *= 1099511628211
	}
	if cursorFresh || sum != lastCursor {
		lastCursor = sum
		cursorFresh = false
	}
}
