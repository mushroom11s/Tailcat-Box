package deskcap

import (
	"image"
	"image/color"
	"testing"
)

func TestFrameSizeFitsInsideTheBudget(t *testing.T) {
	w, h := frameSize(3840, 2160, 1920, 1080)
	if w != 1920 || h != 1080 {
		t.Fatalf("got %d x %d", w, h)
	}
	w, h = frameSize(800, 600, 1920, 1080)
	if w != 800 || h != 600 {
		t.Fatalf("upscaled to %d x %d", w, h)
	}
}

func TestSampleHashChangesWhenAPixelChanges(t *testing.T) {
	a := image.NewRGBA(image.Rect(0, 0, 32, 32))
	b := image.NewRGBA(image.Rect(0, 0, 32, 32))
	if sampleHash(a) != sampleHash(a) {
		t.Fatal("hash was not stable")
	}
	b.Pix[0] = 255
	if sampleHash(a) == sampleHash(b) {
		t.Fatal("a changed pixel was ignored")
	}
}

func TestFitAveragesABlockInsteadOfPickingOnePixel(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 2, 2))
	src.SetRGBA(0, 0, color.RGBA{R: 0, A: 255})
	src.SetRGBA(1, 0, color.RGBA{R: 255, A: 255})
	src.SetRGBA(0, 1, color.RGBA{B: 255, A: 255})
	src.SetRGBA(1, 1, color.RGBA{G: 255, A: 255})
	dst, ok := fit(src, 1, 1).(*image.RGBA)
	if !ok {
		t.Fatal("expected an RGBA image")
	}
	got := dst.RGBAAt(0, 0)
	if got.R < 40 || got.R > 90 || got.G < 40 || got.G > 90 || got.B < 40 || got.B > 90 {
		t.Fatalf("pixel was not averaged: %+v", got)
	}
}

func TestFitKeepsAFrameThatAlreadyFits(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 8, 4))
	if fit(src, 16, 16) != src {
		t.Fatal("a smaller frame should be returned as-is")
	}
}
