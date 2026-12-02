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
)

// ErrPermission means the OS will not capture until the user grants screen recording.
var ErrPermission = errors.New("Screen recording permission is not granted.")

// ErrUnavailable means this session has no silent capture path.
var ErrUnavailable = errors.New("Screen sharing is unavailable on this system.")

var grabMu sync.Mutex

// jpegBudget is the raw JPEG size that still fits a direct frame.
// The sender's base64 cap is larger than this, so a sharp frame is not dropped.
const jpegBudget = 1_000_000

// JPEG returns one desktop frame scaled to fit maxW by maxH.
// A short link gets a high-quality frame. If that is too large, the quality
// steps down instead of throwing the picture away.
func JPEG(maxW, maxH int) ([]byte, error) {
	grabMu.Lock()
	defer grabMu.Unlock()
	img, err := grab()
	if err != nil {
		return nil, err
	}
	fitted := fit(img, maxW, maxH)
	raw, err := encodeJPEG(fitted, 90)
	if err != nil {
		return nil, err
	}
	if len(raw) <= jpegBudget {
		return raw, nil
	}
	raw, err = encodeJPEG(fitted, 82)
	if err != nil {
		return nil, err
	}
	if len(raw) <= jpegBudget {
		return raw, nil
	}
	smallW := maxW * 2 / 3
	smallH := maxH * 2 / 3
	if smallW < 1 {
		smallW = 1
	}
	if smallH < 1 {
		smallH = 1
	}
	return encodeJPEG(fit(img, smallW, smallH), 78)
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
