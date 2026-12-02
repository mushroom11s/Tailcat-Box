//go:build windows

package deskcap

import "testing"

func TestH264EncoderProducesAKeyframe(t *testing.T) {
	enc, err := openH264(64, 64, 500_000)
	if err != nil {
		t.Fatal(err)
	}
	defer enc.close()
	t.Logf("hardware=%v async=%v", enc.hw, enc.async)
	nv12 := make([]byte, 64*64*3/2)
	for i := 0; i < 64*64; i++ {
		nv12[i] = 16
	}
	for i := 64 * 64; i < len(nv12); i++ {
		nv12[i] = 128
	}
	data, desc, key, err := enc.encodeNV12(nv12, true)
	if err != nil {
		t.Fatal(err)
	}
	if !key || len(data) < 8 || len(desc) < 7 || desc[0] != 1 {
		t.Fatalf("key=%v data=%d desc=%d %x", key, len(data), len(desc), desc)
	}
	nv12[0] = 200
	data, _, key, err = enc.encodeNV12(nv12, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) < 8 || key {
		t.Fatalf("second frame key=%v bytes=%d", key, len(data))
	}
}

func TestScaleRectFillsTheVirtualScreen(t *testing.T) {
	x, y, w, h := scaleRect(0, 0, 2133, 1333, 2133, 1333, 3200, 2000)
	if x != 0 || y != 0 || w != 3200 || h != 2000 {
		t.Fatalf("logical desktop landed at %d,%d %dx%d", x, y, w, h)
	}
}

func TestCursorUsesTheSameSpaceAsTheCapture(t *testing.T) {
	preferPhysicalPixels()
	Release()
	var pic Picture
	var err error
	for i := 0; i < 8; i++ {
		pic, err = MotionPicture(2560, 1440)
		if err != nil {
			t.Fatal(err)
		}
		if pic.CursorW > 0 {
			break
		}
	}
	if pic.CursorX < 0 || pic.CursorX > 1 || pic.CursorY < 0 || pic.CursorY > 1 {
		t.Fatalf("cursor %.4f,%.4f is outside the picture", pic.CursorX, pic.CursorY)
	}
	if live.dx == nil || live.dx.virt == nil || len(live.dx.outs) == 0 {
		t.Fatal("capture did not start")
	}
	if live.dx.virt.w != int(metric(smCXVirtualScreen)) || live.dx.outs[0].w != live.dx.virt.w || live.dx.outs[0].h != live.dx.virt.h {
		t.Fatalf("picture %dx%d output %dx%d metrics %dx%d", live.dx.virt.w, live.dx.virt.h, live.dx.outs[0].w, live.dx.outs[0].h, metric(smCXVirtualScreen), metric(smCYVirtualScreen))
	}
	if pic.CursorW > 0 && pic.W < live.dx.virt.w && pic.CursorW >= live.dx.cw {
		t.Fatalf("cursor width %d was not scaled into the %d-wide picture", pic.CursorW, pic.W)
	}
}

func TestMotionPictureUsesH264WhenTheDesktopCanBeDuplicated(t *testing.T) {
	pic, err := MotionPicture(960, 540)
	if err != nil {
		t.Fatal(err)
	}
	if pic.Codec == "" && len(pic.Data) == 0 {
		t.Fatal("expected a first picture")
	}
	t.Logf("codec=%s key=%v bytes=%d cursor=%v hw-fallback-jpeg=%v", pic.Codec, pic.Key, len(pic.Data), pic.CursorOn, pic.Codec == "jpeg")
	if pic.Codec != "h264" {
		t.Fatalf("codec=%s", pic.Codec)
	}
	for i := 0; i < 3; i++ {
		next, err := MotionPicture(960, 540)
		if err != nil {
			t.Fatal(err)
		}
		if next.Codec == "jpeg" {
			t.Fatalf("frame %d fell back to jpeg", i)
		}
	}
}

func TestBitrateKeepsTextSharpWithoutRunningAway(t *testing.T) {
	if got := bitrateFor(1920, 1080); got != 12_000_000 {
		t.Fatalf("1080p = %d", got)
	}
	if got := bitrateFor(2560, 1440); got > 24_000_000 || got < 12_000_000 {
		t.Fatalf("1440p = %d", got)
	}
	if got := bitrateFor(320, 180); got != 1_500_000 {
		t.Fatalf("floor = %d", got)
	}
}
