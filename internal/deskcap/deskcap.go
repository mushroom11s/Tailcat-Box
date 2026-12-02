// Package deskcap grabs the whole desktop without a screen picker.
// Windows uses GDI on the virtual screen. macOS uses screencapture after
// Screen Recording is allowed. Linux uses grim on Wayland and xwd on X11.
package deskcap

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"sync"
	"sync/atomic"
)

// ErrPermission means the OS will not capture until the user grants screen recording.
var ErrPermission = errors.New("Screen recording permission is not granted.")

// ErrUnavailable means this session has no silent capture path.
var ErrUnavailable = errors.New("Screen sharing is unavailable on this system.")

var grabMu sync.Mutex

// jpegBudget keeps one frame small enough to cross a low-latency link
// before the next frame is due. A larger picture looks sharp for one tick
// and then stalls the pointer behind it.
const jpegBudget = 220_000

// motionBudget is the live-picture cap. One encode at a modest quality
// stays inside a 30 fps interval. A second, smaller encode runs only when
// the screen is a photograph that would otherwise clog the link.
const motionBudget = 160_000

// motionSum is a sample of the last picture that was actually sent.
// An unchanged desktop is not encoded or sent again.
var (
	motionSum    uint64
	fallbackHash uint64 = 1
)

// JPEG returns one desktop frame scaled to fit maxW by maxH.
// Quality steps down when the frame would take too long to send.
func JPEG(maxW, maxH int) ([]byte, error) {
	grabMu.Lock()
	defer grabMu.Unlock()
	img, err := grabFor(maxW, maxH)
	if err != nil {
		return nil, err
	}
	fitted := fit(img, maxW, maxH)
	raw, err := encodeJPEG(fitted, 74)
	if err != nil {
		return nil, err
	}
	if len(raw) <= jpegBudget {
		return raw, nil
	}
	raw, err = encodeJPEG(fitted, 60)
	if err != nil {
		return nil, err
	}
	if len(raw) <= jpegBudget {
		return raw, nil
	}
	smallW := maxW * 3 / 4
	smallH := maxH * 3 / 4
	if smallW < 1 {
		smallW = 1
	}
	if smallH < 1 {
		smallH = 1
	}
	return encodeJPEG(fit(img, smallW, smallH), 52)
}

// Picture is one live desktop update. An empty Data means the screen
// did not change; CursorOn can still be set when only the pointer moved.
type Picture struct {
	Codec         string
	Name          string
	Key           bool
	W, H          int
	Desc          []byte
	Data          []byte
	CursorOn      bool
	CursorX       float64
	CursorY       float64
	CursorVisible bool
	// CursorShowing is the system cursor's own visibility. A hidden cursor
	// still has a handle, so CursorVisible alone cannot tell a game from the desktop.
	CursorShowing bool
	// CursorArrow is the ordinary pointer. Smart mode leaves that one out of
	// the picture and lets the controller use its own cursor.
	CursorArrow bool
	CursorW     int
	CursorH     int
	CursorHotX  int
	CursorHotY  int
	CursorPNG   []byte
}

// pointerMode is empty until a remote session asks for one.
// Empty and "remote" draw the controlled cursor into the picture.
var pointerMode atomic.Value

func init() {
	pointerMode.Store("")
}

// SetPointerMode chooses which cursor is visible during a remote visit.
// smart draws only a special controlled cursor. local draws none.
// Anything else draws the controlled cursor whenever it is showing.
func SetPointerMode(mode string) {
	switch mode {
	case "local", "remote", "smart":
		pointerMode.Store(mode)
	default:
		pointerMode.Store("")
	}
}

// PointerMode is the current remote cursor choice. Empty means draw it.
func PointerMode() string {
	mode, _ := pointerMode.Load().(string)
	return mode
}

// BakePointer reports whether this frame should contain the controlled cursor.
// The normal arrow stays out in smart mode, so the controller does not see two pointers.
func BakePointer(mode string, showing, arrow bool) bool {
	if !showing {
		return false
	}
	switch mode {
	case "local":
		return false
	case "smart":
		return !arrow
	default:
		return true
	}
}

// ResetMotion forces the next live frame to be sent even when the
// desktop looks like the previous visit.
func ResetMotion() {
	grabMu.Lock()
	motionSum = 0
	forceKey = true
	cursorFresh = true
	resetLive()
	grabMu.Unlock()
}

// forceKey and cursorFresh are set under grabMu. The Windows live path
// reads them when a visit starts so the guest gets a keyframe and a cursor.
var (
	forceKey    bool = true
	cursorFresh bool = true
)

// MotionJPEG returns a live desktop frame, or nil when the picture has
// not changed. The caller keeps the previous frame on screen.
func MotionJPEG(maxW, maxH int) ([]byte, error) {
	grabMu.Lock()
	defer grabMu.Unlock()
	return motionJPEGLocked(maxW, maxH)
}

func motionJPEGLocked(maxW, maxH int) ([]byte, error) {
	img, err := grabFor(maxW, maxH)
	if err != nil {
		return nil, err
	}
	sum := sampleHash(img)
	if sum != 0 && sum == motionSum {
		return nil, nil
	}
	raw, err := encodeJPEG(img, 55)
	if err != nil {
		return nil, err
	}
	if len(raw) > motionBudget {
		smallW := maxW * 3 / 4
		smallH := maxH * 3 / 4
		if smallW < 1 {
			smallW = 1
		}
		if smallH < 1 {
			smallH = 1
		}
		raw, err = encodeJPEG(fit(img, smallW, smallH), 42)
		if err != nil {
			return nil, err
		}
	}
	motionSum = sum
	return raw, nil
}

// sampleHash walks a sparse set of pixels. A cursor or a window edge
// still changes it, and hashing every pixel would cost as much as encoding.
func sampleHash(img image.Image) uint64 {
	rgba, ok := img.(*image.RGBA)
	if !ok || rgba == nil || len(rgba.Pix) == 0 {
		// A picture we cannot sample must still be sent. Reusing one
		// constant would drop every later frame.
		fallbackHash++
		return fallbackHash
	}
	h := uint64(14695981039346656037)
	const step = 32
	for i := 0; i < len(rgba.Pix); i += step {
		h ^= uint64(rgba.Pix[i])
		h *= 1099511628211
	}
	h ^= uint64(rgba.Rect.Dx()) << 16
	h ^= uint64(rgba.Rect.Dy())
	if h == 0 {
		h = 1
	}
	return h
}

func frameSize(srcW, srcH, maxW, maxH int) (int, int) {
	if srcW <= 0 || srcH <= 0 {
		return 0, 0
	}
	if maxW < 1 {
		maxW = srcW
	}
	if maxH < 1 {
		maxH = srcH
	}
	if srcW <= maxW && srcH <= maxH {
		return srcW, srcH
	}
	scale := math.Min(float64(maxW)/float64(srcW), float64(maxH)/float64(srcH))
	return max(1, int(math.Round(float64(srcW)*scale))), max(1, int(math.Round(float64(srcH)*scale)))
}

func encodeJPEG(img image.Image, quality int) ([]byte, error) {
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func fit(src image.Image, maxW, maxH int) image.Image {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return src
	}
	if maxW < 1 {
		maxW = w
	}
	if maxH < 1 {
		maxH = h
	}
	if w <= maxW && h <= maxH {
		return src
	}
	scale := math.Min(float64(maxW)/float64(w), float64(maxH)/float64(h))
	nw := int(math.Max(1, math.Round(float64(w)*scale)))
	nh := int(math.Max(1, math.Round(float64(h)*scale)))
	if rgba, ok := src.(*image.RGBA); ok {
		return scaleRGBA(rgba, nw, nh)
	}
	return scaleGeneric(src, nw, nh)
}

// scaleRGBA averages each source block into one pixel. Picking a single
// source pixel makes text look soft after the frame is scaled down.
func scaleRGBA(src *image.RGBA, nw, nh int) *image.RGBA {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	dst := image.NewRGBA(image.Rect(0, 0, nw, nh))
	for y := 0; y < nh; y++ {
		y0 := b.Min.Y + y*h/nh
		y1 := b.Min.Y + (y+1)*h/nh
		if y1 <= y0 {
			y1 = y0 + 1
		}
		for x := 0; x < nw; x++ {
			x0 := b.Min.X + x*w/nw
			x1 := b.Min.X + (x+1)*w/nw
			if x1 <= x0 {
				x1 = x0 + 1
			}
			var r, g, bl, n int
			for sy := y0; sy < y1; sy++ {
				for sx := x0; sx < x1; sx++ {
					i := src.PixOffset(sx, sy)
					r += int(src.Pix[i])
					g += int(src.Pix[i+1])
					bl += int(src.Pix[i+2])
					n++
				}
			}
			if n == 0 {
				continue
			}
			o := dst.PixOffset(x, y)
			dst.Pix[o] = byte(r / n)
			dst.Pix[o+1] = byte(g / n)
			dst.Pix[o+2] = byte(bl / n)
			dst.Pix[o+3] = 255
		}
	}
	return dst
}

func scaleGeneric(src image.Image, nw, nh int) *image.RGBA {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	dst := image.NewRGBA(image.Rect(0, 0, nw, nh))
	for y := 0; y < nh; y++ {
		y0 := b.Min.Y + y*h/nh
		y1 := b.Min.Y + (y+1)*h/nh
		if y1 <= y0 {
			y1 = y0 + 1
		}
		for x := 0; x < nw; x++ {
			x0 := b.Min.X + x*w/nw
			x1 := b.Min.X + (x+1)*w/nw
			if x1 <= x0 {
				x1 = x0 + 1
			}
			var r, g, bl, n int
			for sy := y0; sy < y1; sy++ {
				for sx := x0; sx < x1; sx++ {
					cr, cg, cb, _ := src.At(sx, sy).RGBA()
					r += int(cr >> 8)
					g += int(cg >> 8)
					bl += int(cb >> 8)
					n++
				}
			}
			if n == 0 {
				continue
			}
			dst.SetRGBA(x, y, color.RGBA{R: uint8(r / n), G: uint8(g / n), B: uint8(bl / n), A: 255})
		}
	}
	return dst
}
