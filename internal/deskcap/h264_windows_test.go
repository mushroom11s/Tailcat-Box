//go:build windows

package deskcap

import (
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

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

func TestScaledPictureKeepsTheDesktopAspect(t *testing.T) {
	preferPhysicalPixels()
	Release()
	t.Cleanup(Release)
	vw := int(metric(smCXVirtualScreen))
	vh := int(metric(smCYVirtualScreen))
	if vw < 2 || vh < 2 {
		t.Fatal("no desktop")
	}
	for _, max := range [][2]int{{2560, 1440}, {1920, 1080}, {1280, 720}, {960, 540}} {
		Release()
		var pic Picture
		var err error
		for i := 0; i < 6; i++ {
			pic, err = MotionPicture(max[0], max[1])
			if err != nil {
				t.Fatal(err)
			}
			if pic.W > 0 && pic.H > 0 && len(pic.Data) > 0 {
				break
			}
		}
		if live.dx == nil || live.dx.virt == nil || live.dx.scaled == nil {
			t.Fatalf("%dx%d capture missing", max[0], max[1])
		}
		wantW, wantH := evenSize(vw, vh, max[0], max[1])
		ow, oh := uint32(0), uint32(0)
		if live.enc != nil {
			ow, oh, _ = negotiatedSize(live.enc.mft)
		}
		t.Logf("cap %dx%d desktop %dx%d picture %dx%d scaled %dx%d codec %s encoder %dx%d desc %d", max[0], max[1], live.dx.virt.w, live.dx.virt.h, pic.W, pic.H, live.dx.scaled.w, live.dx.scaled.h, pic.Codec, ow, oh, len(pic.Desc))
		if ow > 0 && (int(ow) != pic.W || int(oh) != pic.H) {
			t.Fatalf("encoder outputs %dx%d but the picture is %dx%d", ow, oh, pic.W, pic.H)
		}
		if pic.W != wantW || pic.H != wantH {
			t.Fatalf("picture %dx%d, want the desktop fitted to %dx%d", pic.W, pic.H, wantW, wantH)
		}
		if live.dx.scaled.w*vh != live.dx.scaled.h*vw && abs(live.dx.scaled.w*vh-live.dx.scaled.h*vw) > vh+vw {
			t.Fatalf("scaled %dx%d does not match desktop %dx%d", live.dx.scaled.w, live.dx.scaled.h, vw, vh)
		}
	}
}

func negotiatedSize(mft uintptr) (uint32, uint32, error) {
	var mt uintptr
	hr := call(mft, slotGetOutType, 0, uintptr(unsafe.Pointer(&mt)))
	if int32(hr) < 0 || mt == 0 {
		return 0, 0, errSize
	}
	defer release(mt)
	var v uint64
	hr = call(mt, 8, uintptr(unsafe.Pointer(&mfFrameSize)), uintptr(unsafe.Pointer(&v)))
	if int32(hr) < 0 {
		return 0, 0, errSize
	}
	return uint32(v >> 32), uint32(v), nil
}

var errSize = errString("size")

type errString string

func (e errString) Error() string { return string(e) }

func TestSendInputFractionLandsOnTheDesktop(t *testing.T) {
	preferPhysicalPixels()
	user := windows.NewLazySystemDLL("user32.dll")
	getPos := user.NewProc("GetCursorPos")
	setPos := user.NewProc("SetCursorPos")
	send := user.NewProc("SendInput")
	var before struct{ X, Y int32 }
	_, _, _ = getPos.Call(uintptr(unsafe.Pointer(&before)))
	defer setPos.Call(uintptr(before.X), uintptr(before.Y))
	vw := int(metric(smCXVirtualScreen))
	vh := int(metric(smCYVirtualScreen))
	vx := int(metric(smXVirtualScreen))
	vy := int(metric(smYVirtualScreen))
	frac := 0.25
	in := mouseProbe{
		Dx:   int32(frac * 65535),
		Dy:   int32(frac * 65535),
		Flag: 0x0001 | 0x8000 | 0x4000,
	}
	ret, _, _ := send.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
	var after struct{ X, Y int32 }
	_, _, _ = getPos.Call(uintptr(unsafe.Pointer(&after)))
	wantX := vx + int(frac*float64(vw))
	wantY := vy + int(frac*float64(vh))
	t.Logf("send=%d cursor %d,%d want %d,%d desktop origin %d,%d size %dx%d", ret, after.X, after.Y, wantX, wantY, vx, vy, vw, vh)
	if abs(int(after.X)-wantX) > 3 || abs(int(after.Y)-wantY) > 3 {
		t.Fatalf("mouse landed at %d,%d, the picture fraction wants %d,%d", after.X, after.Y, wantX, wantY)
	}
}

type mouseProbe struct {
	Type  uint32
	Pad   uint32
	Dx    int32
	Dy    int32
	Data  uint32
	Flag  uint32
	Time  uint32
	Pad2  uint32
	Extra uintptr
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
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
