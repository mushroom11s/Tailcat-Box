//go:build windows

package deskcap

import (
	"fmt"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	mfplat                = windows.NewLazySystemDLL("mfplat.dll")
	ole32                 = windows.NewLazySystemDLL("ole32.dll")
	procMFStartup         = mfplat.NewProc("MFStartup")
	procMFShutdown        = mfplat.NewProc("MFShutdown")
	procMFTEnumEx         = mfplat.NewProc("MFTEnumEx")
	procMFCreateMediaType = mfplat.NewProc("MFCreateMediaType")
	procMFCreateSample    = mfplat.NewProc("MFCreateSample")
	procMFCreateMemoryBuf = mfplat.NewProc("MFCreateMemoryBuffer")
	procCoCreateInstance  = ole32.NewProc("CoCreateInstance")
	procCoInitializeEx    = ole32.NewProc("CoInitializeEx")
)

const (
	mfVersion         = 0x00020070
	mfStartupLite     = 0x1
	clsctxInproc      = 0x1
	mftFlagHardware   = 0x4
	mftFlagSort       = 0x40
	mftNeedMoreInput  = 0xC00D6D72
	mftStreamChange   = 0xC00D6D61
	mftOutputProvides = 0x100
	mftMsgBegin       = 0x10000000
	mftMsgStart       = 0x10000003
	meNeedInput       = 601
	meHaveOutput      = 602
	mfEventNoWait     = 1
	frameTick         = 166667 // 60 fps, in 100-nanosecond units
	slotSetUINT32     = 21
	slotSetUINT64     = 22
	slotSetGUID       = 24
	slotGetBlobSize   = 14
	slotGetBlob       = 15
	slotGetUINT32     = 7
	slotOutInfo       = 7
	slotGetAttrs      = 8
	slotSetInType     = 15
	slotSetOutType    = 16
	slotGetOutType    = 18
	slotProcessMsg    = 23
	slotProcessIn     = 24
	slotProcessOut    = 25
	slotSampleTime    = 36
	slotSampleDur     = 38
	slotAddBuffer     = 42
	slotContiguous    = 41
	slotBufLock       = 3
	slotBufUnlock     = 4
	slotBufSetLen     = 6
	slotActivate      = 33
	slotEventType     = 33
	slotEventGet      = 3
	slotCodecSet      = 9
)

var (
	iidIMFTransform = guid(0xbf94c121, 0x5b05, 0x4e6f, 0x80, 0x00, 0xba, 0x59, 0x89, 0x61, 0x41, 0x4d)
	iidIMFEventGen  = guid(0x2cd0bd52, 0xbcd5, 0x4b89, 0xb6, 0x2c, 0xea, 0xdc, 0x0c, 0x03, 0x1e, 0x7d)
	iidICodecAPI    = guid(0x901db4c7, 0x31ce, 0x41a2, 0x85, 0xdc, 0x8f, 0xa0, 0xbf, 0x41, 0xb8, 0xda)
	clsidH264       = guid(0x6ca50344, 0x051a, 0x4ded, 0x97, 0x79, 0xa4, 0x33, 0x05, 0x16, 0x5e, 0x35)
	catVideoEncoder = guid(0xf79eac7d, 0xe545, 0x4387, 0xbd, 0xee, 0xd6, 0x47, 0xd7, 0xbd, 0xe4, 0x2a)
	mfMediaVideo    = guid(0x73646976, 0x0000, 0x0010, 0x80, 0x00, 0x00, 0xaa, 0x00, 0x38, 0x9b, 0x71)
	mfFmtH264       = guid(0x34363248, 0x0000, 0x0010, 0x80, 0x00, 0x00, 0xaa, 0x00, 0x38, 0x9b, 0x71)
	mfFmtNV12       = guid(0x3231564e, 0x0000, 0x0010, 0x80, 0x00, 0x00, 0xaa, 0x00, 0x38, 0x9b, 0x71)
	mfMajor         = guid(0x48eba18e, 0xf8c9, 0x4687, 0xbf, 0x11, 0x0a, 0x74, 0xc9, 0xf9, 0x6a, 0x8f)
	mfSubtype       = guid(0xf7e34c9a, 0x42e8, 0x4714, 0xb7, 0x4b, 0xcb, 0x29, 0xd7, 0x2c, 0x35, 0xe5)
	mfFrameSize     = guid(0x1652c33d, 0xd6b2, 0x4012, 0xb8, 0x34, 0x72, 0x03, 0x08, 0x49, 0xa3, 0x7d)
	mfFrameRate     = guid(0xc459a2e8, 0x3d2c, 0x4e44, 0xb1, 0x32, 0xfe, 0xe5, 0x15, 0x6c, 0x7b, 0xb0)
	mfAspect        = guid(0xc6376a1e, 0x8d0a, 0x4027, 0xbe, 0x45, 0x6d, 0x9a, 0x0a, 0xd3, 0x9b, 0xb6)
	mfInterlace     = guid(0xe2724bb8, 0xe676, 0x4806, 0xb4, 0xb2, 0xa8, 0xd6, 0xef, 0xb4, 0x4c, 0xcd)
	mfBitrate       = guid(0x20332624, 0xfb0d, 0x4d9e, 0xbd, 0x0d, 0xcb, 0xf6, 0x78, 0x6c, 0x10, 0x2e)
	mfProfile       = guid(0xad76a80b, 0x2d5c, 0x4e0b, 0xb3, 0x75, 0x64, 0xe5, 0x20, 0x13, 0x70, 0x36)
	mfSeqHeader     = guid(0x3c036de7, 0x3ad0, 0x4c9e, 0x92, 0x16, 0xee, 0x6d, 0x6a, 0xc2, 0x1c, 0xb3)
	mfLowLatency    = guid(0x9c27891a, 0xed7a, 0x40e1, 0x88, 0xe8, 0xb2, 0x27, 0x27, 0xa0, 0x24, 0xee)
	mfAsync         = guid(0xf81a699a, 0x649a, 0x497d, 0x8c, 0x73, 0x29, 0xf8, 0xfe, 0xd6, 0xad, 0x7a)
	mfAsyncUnlock   = guid(0xe5666d6b, 0x3422, 0x4eb6, 0xa4, 0x21, 0xda, 0x7d, 0xb1, 0xf8, 0xe2, 0x07)
	mfStride        = guid(0x644b4e48, 0x1e02, 0x4516, 0xb0, 0xeb, 0xc0, 0x1c, 0xa9, 0xd4, 0x9a, 0xc6)
	codecRateMode   = guid(0x1c0608e9, 0x370c, 0x4710, 0x8a, 0x58, 0xcb, 0x61, 0x81, 0xc4, 0x24, 0x23)
	codecBitrate    = guid(0xf7222374, 0x2144, 0x4815, 0xb5, 0x50, 0xa3, 0x7f, 0x8e, 0x12, 0xee, 0x52)
	codecGOP        = guid(0x95f31b26, 0x95a4, 0x41aa, 0x93, 0x03, 0x24, 0x6a, 0x7f, 0xc6, 0xee, 0xf1)
	codecBFrames    = guid(0x8d390aac, 0xdc5c, 0x4200, 0xb5, 0x7f, 0x81, 0x4d, 0x04, 0xba, 0xba, 0xb2)
	codecForceKey   = guid(0x398c1b98, 0x8353, 0x475a, 0x9e, 0xf2, 0x8f, 0x26, 0x5d, 0x26, 0x03, 0x45)
	codecLowLatency = guid(0x9c27891a, 0xed7a, 0x40e1, 0x88, 0xe8, 0xb2, 0x27, 0x27, 0xa0, 0x24, 0xee)
)

type mftTypeInfo struct {
	major windows.GUID
	sub   windows.GUID
}

type h264Encoder struct {
	mft      uintptr
	events   uintptr
	codec    uintptr
	async    bool
	hw       bool
	provides bool
	outSize  int
	w, h     int
	desc     []byte
	avc      string
	nv12     []byte
	clock    int64
}

func startupMedia() error {
	hr, _, _ := procCoInitializeEx.Call(0, 0)
	if int32(hr) < 0 && uint32(hr) != 0x80010106 { // RPC_E_CHANGED_MODE
		return fmt.Errorf("com 0x%x", uint32(hr))
	}
	hr, _, _ = procMFStartup.Call(mfVersion, mfStartupLite)
	if int32(hr) < 0 {
		return fmt.Errorf("mf 0x%x", uint32(hr))
	}
	return nil
}

func openH264(w, h, bitrate int) (*h264Encoder, error) {
	if err := startupMedia(); err != nil {
		return nil, err
	}
	if mft, hw, err := activateHardware(); err == nil && mft != 0 {
		enc, err := configureH264(mft, w, h, bitrate, true, hw)
		if err == nil {
			return enc, nil
		}
		release(mft)
	}
	mft, err := createSoftware()
	if err != nil {
		return nil, err
	}
	enc, err := configureH264(mft, w, h, bitrate, false, false)
	if err != nil {
		release(mft)
		return nil, err
	}
	return enc, nil
}

func activateHardware() (uintptr, bool, error) {
	info := mftTypeInfo{major: mfMediaVideo, sub: mfFmtH264}
	var list uintptr
	var count uint32
	hr, _, _ := procMFTEnumEx.Call(
		uintptr(unsafe.Pointer(&catVideoEncoder)),
		mftFlagHardware|mftFlagSort,
		0,
		uintptr(unsafe.Pointer(&info)),
		uintptr(unsafe.Pointer(&list)),
		uintptr(unsafe.Pointer(&count)),
	)
	if int32(hr) < 0 || count == 0 || list == 0 {
		return 0, false, fmt.Errorf("no hardware encoder")
	}
	defer windows.CoTaskMemFree(unsafe.Pointer(list))
	ptrs := unsafe.Slice((*uintptr)(unsafe.Pointer(list)), count)
	var chosen uintptr
	for _, act := range ptrs {
		if act == 0 {
			continue
		}
		if chosen == 0 {
			var mft uintptr
			hr = call(act, slotActivate, uintptr(unsafe.Pointer(&iidIMFTransform)), uintptr(unsafe.Pointer(&mft)))
			if int32(hr) >= 0 && mft != 0 {
				chosen = mft
			}
		}
		release(act)
	}
	if chosen == 0 {
		return 0, false, fmt.Errorf("hardware encoder did not start")
	}
	return chosen, true, nil
}

func createSoftware() (uintptr, error) {
	var mft uintptr
	hr, _, _ := procCoCreateInstance.Call(
		uintptr(unsafe.Pointer(&clsidH264)),
		0,
		clsctxInproc,
		uintptr(unsafe.Pointer(&iidIMFTransform)),
		uintptr(unsafe.Pointer(&mft)),
	)
	if int32(hr) < 0 || mft == 0 {
		return 0, fmt.Errorf("h264 encoder 0x%x", uint32(hr))
	}
	return mft, nil
}

func configureH264(mft uintptr, w, h, bitrate int, unlock, hw bool) (*h264Encoder, error) {
	enc := &h264Encoder{mft: mft, hw: hw, w: w, h: h, nv12: make([]byte, w*h*3/2)}
	var attrs uintptr
	if int32(call(mft, slotGetAttrs, uintptr(unsafe.Pointer(&attrs)))) >= 0 && attrs != 0 {
		if unlock {
			_ = setU32(attrs, &mfAsyncUnlock, 1)
		}
		var async uint32
		if getU32(attrs, &mfAsync, &async) == nil && async != 0 {
			enc.async = true
			if !unlock {
				_ = setU32(attrs, &mfAsyncUnlock, 1)
			}
		}
		_ = setU32(attrs, &mfLowLatency, 1)
		release(attrs)
	}
	enc.codec = tuneEncoder(mft, bitrate)
	out, err := mediaType(mfFmtH264, w, h, bitrate, true)
	if err != nil {
		return nil, err
	}
	hr := call(mft, slotSetOutType, 0, out, 0)
	if int32(hr) < 0 {
		release(out)
		return nil, fmt.Errorf("output type 0x%x", uint32(hr))
	}
	enc.desc, enc.avc = sequenceHeader(out)
	release(out)
	in, err := mediaType(mfFmtNV12, w, h, bitrate, false)
	if err != nil {
		return nil, err
	}
	hr = call(mft, slotSetInType, 0, in, 0)
	release(in)
	if int32(hr) < 0 {
		return nil, fmt.Errorf("input type 0x%x", uint32(hr))
	}
	var info struct {
		flags uint32
		size  uint32
		align uint32
	}
	_ = call(mft, slotOutInfo, 0, uintptr(unsafe.Pointer(&info)))
	enc.provides = info.flags&mftOutputProvides != 0
	enc.outSize = int(info.size)
	if enc.outSize < w*h {
		enc.outSize = w * h
	}
	if ev, err := query(mft, &iidIMFEventGen); err == nil {
		enc.events = ev
	}
	_ = call(mft, slotProcessMsg, mftMsgBegin, 0)
	_ = call(mft, slotProcessMsg, mftMsgStart, 0)
	return enc, nil
}

func tuneEncoder(mft uintptr, bitrate int) uintptr {
	api, err := query(mft, &iidICodecAPI)
	if err != nil {
		return 0
	}
	_ = codecSetVariant(api, &codecLowLatency, varBool(true))
	_ = codecSet(api, &codecRateMode, 0)
	_ = codecSet(api, &codecBitrate, uint32(bitrate))
	_ = codecSet(api, &codecGOP, 120)
	_ = codecSet(api, &codecBFrames, 0)
	return api
}

func (e *h264Encoder) close() {
	if e == nil {
		return
	}
	release(e.codec)
	release(e.events)
	release(e.mft)
	e.mft = 0
}

func (e *h264Encoder) encodeNV12(nv12 []byte, key bool) (data, desc []byte, isKey bool, err error) {
	if key && e.codec != 0 {
		_ = codecSet(e.codec, &codecForceKey, 1)
	}
	sample, err := wrapNV12(nv12, e.clock, len(nv12))
	if err != nil {
		return nil, nil, false, err
	}
	e.clock += frameTick
	if e.async && e.events != 0 {
		data, err = e.pullAsync(sample)
	} else {
		hr := call(e.mft, slotProcessIn, 0, sample, 0)
		if int32(hr) < 0 {
			release(sample)
			return nil, nil, false, fmt.Errorf("encode 0x%x", uint32(hr))
		}
		var accept uint32
		acc := call(e.mft, 19, 0, uintptr(unsafe.Pointer(&accept)))
		data, err = e.pullSync()
		if err != nil {
			again, err2 := wrapNV12(nv12, e.clock, len(nv12))
			if err2 == nil {
				e.clock += frameTick
				hr = call(e.mft, slotProcessIn, 0, again, 0)
				if int32(hr) >= 0 {
					data, err = e.pullSync()
				}
				release(again)
			}
		}
		release(sample)
		if err != nil {
			err = fmt.Errorf("%w accept=0x%x/%d", err, uint32(acc), accept)
		}
	}
	if err != nil || len(data) == 0 {
		return nil, nil, false, err
	}
	nals := annexBSplit(data)
	isKey = key || nalIsKey(nals)
	if fresh, name, ok := avcCFromNALs(nals); ok {
		e.desc = fresh
		if name != "" {
			e.avc = name
		}
	}
	return avccFrame(nals, isKey), e.desc, isKey, nil
}

func (e *h264Encoder) pullSync() ([]byte, error) {
	var out []byte
	for i := 0; i < 4; i++ {
		raw, hr, err := e.processOut()
		if uint32(hr) == mftNeedMoreInput {
			break
		}
		if err != nil {
			if len(out) > 0 {
				break
			}
			return nil, err
		}
		if len(raw) > 0 {
			out = append(out, raw...)
		}
	}
	if len(out) == 0 {
		var inInfo struct {
			flags uint32
			size  uint32
			align uint32
		}
		inHR := call(e.mft, 6, 0, uintptr(unsafe.Pointer(&inInfo)))
		return nil, fmt.Errorf("no frame in=0x%x size=%d align=%d flags=0x%x provides=%v out=%d", uint32(inHR), inInfo.size, inInfo.align, inInfo.flags, e.provides, e.outSize)
	}
	return out, nil
}

func (e *h264Encoder) pullAsync(sample uintptr) ([]byte, error) {
	defer release(sample)
	if e.events == 0 {
		return nil, fmt.Errorf("hardware encoder has no events")
	}
	submitted := false
	var out []byte
	var outErr error
	var outHR uintptr
	seen := make([]uint32, 0, 8)
	for i := 0; i < 80; i++ {
		ev := e.nextEvent()
		if ev == 0 {
			time.Sleep(time.Millisecond)
			continue
		}
		var kind uint32
		hr := call(ev, slotEventType, uintptr(unsafe.Pointer(&kind)))
		release(ev)
		if int32(hr) < 0 {
			continue
		}
		if len(seen) < 8 {
			seen = append(seen, kind)
		}
		switch kind {
		case meNeedInput:
			if !submitted {
				hr = call(e.mft, slotProcessIn, 0, sample, 0)
				submitted = int32(hr) >= 0
			}
		case meHaveOutput:
			raw, hr, err := e.processOut()
			outHR, outErr = hr, err
			if err == nil && len(raw) > 0 {
				out = append(out, raw...)
				if submitted {
					return out, nil
				}
			}
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("hardware encoder timed out events=%v submitted=%v out=0x%x %v provides=%v", seen, submitted, uint32(outHR), outErr, e.provides)
	}
	return out, nil
}

func (e *h264Encoder) acceptOutputChange() error {
	var mt uintptr
	hr := call(e.mft, 14, 0, 0, uintptr(unsafe.Pointer(&mt)))
	if int32(hr) < 0 || mt == 0 {
		return fmt.Errorf("output change 0x%x", uint32(hr))
	}
	hr = call(e.mft, slotSetOutType, 0, mt, 0)
	if desc, name := sequenceHeader(mt); len(desc) > 0 {
		e.desc = desc
		if name != "" {
			e.avc = name
		}
	}
	release(mt)
	if int32(hr) < 0 {
		return fmt.Errorf("reset output 0x%x", uint32(hr))
	}
	var info struct {
		flags uint32
		size  uint32
		align uint32
	}
	_ = call(e.mft, slotOutInfo, 0, uintptr(unsafe.Pointer(&info)))
	e.provides = info.flags&mftOutputProvides != 0
	if int(info.size) > e.outSize {
		e.outSize = int(info.size)
	}
	return nil
}

func (e *h264Encoder) nextEvent() uintptr {
	if e.events == 0 {
		return 0
	}
	var ev uintptr
	hr := call(e.events, slotEventGet, mfEventNoWait, uintptr(unsafe.Pointer(&ev)))
	if int32(hr) < 0 {
		return 0
	}
	return ev
}

func (e *h264Encoder) processOut() ([]byte, uintptr, error) {
	var buf struct {
		id     uint32
		_      uint32
		sample uintptr
		status uint32
		_      uint32
		events uintptr
	}
	if !e.provides {
		sample, err := wrapNV12(make([]byte, e.outSize), 0, 0)
		if err != nil {
			return nil, 0, err
		}
		buf.sample = sample
	}
	var status uint32
	hr := call(e.mft, slotProcessOut, 0, 1, uintptr(unsafe.Pointer(&buf)), uintptr(unsafe.Pointer(&status)))
	if uint32(hr) == mftNeedMoreInput {
		release(buf.sample)
		return nil, hr, nil
	}
	if uint32(hr) == mftStreamChange {
		release(buf.sample)
		if err := e.acceptOutputChange(); err != nil {
			return nil, hr, err
		}
		return e.processOut()
	}
	if int32(hr) < 0 {
		release(buf.sample)
		return nil, hr, fmt.Errorf("output 0x%x", uint32(hr))
	}
	defer release(buf.sample)
	raw, err := readSample(buf.sample)
	return raw, hr, err
}

func wrapNV12(nv12 []byte, when int64, used int) (uintptr, error) {
	var sample uintptr
	hr, _, _ := procMFCreateSample.Call(uintptr(unsafe.Pointer(&sample)))
	if int32(hr) < 0 || sample == 0 {
		return 0, fmt.Errorf("sample 0x%x", uint32(hr))
	}
	var mem uintptr
	hr, _, _ = procMFCreateMemoryBuf.Call(uintptr(len(nv12)), uintptr(unsafe.Pointer(&mem)))
	if int32(hr) < 0 || mem == 0 {
		release(sample)
		return 0, fmt.Errorf("buffer 0x%x", uint32(hr))
	}
	var ptr *byte
	var max, cur uint32
	hr = call(mem, slotBufLock, uintptr(unsafe.Pointer(&ptr)), uintptr(unsafe.Pointer(&max)), uintptr(unsafe.Pointer(&cur)))
	if int32(hr) < 0 || ptr == nil {
		release(mem)
		release(sample)
		return 0, fmt.Errorf("lock 0x%x", uint32(hr))
	}
	copy(unsafe.Slice(ptr, len(nv12)), nv12)
	call(mem, slotBufUnlock)
	hr = call(mem, slotBufSetLen, uintptr(used))
	if int32(hr) < 0 {
		release(mem)
		release(sample)
		return 0, fmt.Errorf("set length 0x%x", uint32(hr))
	}
	hr = call(sample, slotAddBuffer, mem)
	release(mem)
	if int32(hr) < 0 {
		release(sample)
		return 0, fmt.Errorf("add buffer 0x%x", uint32(hr))
	}
	call(sample, slotSampleTime, uintptr(when))
	call(sample, slotSampleDur, uintptr(frameTick))
	return sample, nil
}

func readSample(sample uintptr) ([]byte, error) {
	if sample == 0 {
		return nil, fmt.Errorf("empty sample")
	}
	var mem uintptr
	hr := call(sample, slotContiguous, uintptr(unsafe.Pointer(&mem)))
	if int32(hr) < 0 || mem == 0 {
		return nil, fmt.Errorf("sample bytes 0x%x", uint32(hr))
	}
	defer release(mem)
	var ptr *byte
	var max, cur uint32
	hr = call(mem, slotBufLock, uintptr(unsafe.Pointer(&ptr)), uintptr(unsafe.Pointer(&max)), uintptr(unsafe.Pointer(&cur)))
	if int32(hr) < 0 || ptr == nil || cur == 0 {
		return nil, fmt.Errorf("sample lock 0x%x", uint32(hr))
	}
	defer call(mem, slotBufUnlock)
	out := make([]byte, cur)
	copy(out, unsafe.Slice(ptr, cur))
	return out, nil
}

func mediaType(sub windows.GUID, w, h, bitrate int, h264 bool) (uintptr, error) {
	var mt uintptr
	hr, _, _ := procMFCreateMediaType.Call(uintptr(unsafe.Pointer(&mt)))
	if int32(hr) < 0 || mt == 0 {
		return 0, fmt.Errorf("media type 0x%x", uint32(hr))
	}
	if err := setGUID(mt, &mfMajor, &mfMediaVideo); err != nil {
		release(mt)
		return 0, err
	}
	if err := setGUID(mt, &mfSubtype, &sub); err != nil {
		release(mt)
		return 0, err
	}
	_ = setU64(mt, &mfFrameSize, pack64(uint32(w), uint32(h)))
	_ = setU64(mt, &mfFrameRate, pack64(60, 1))
	_ = setU64(mt, &mfAspect, pack64(1, 1))
	_ = setU32(mt, &mfInterlace, 2)
	if h264 {
		_ = setU32(mt, &mfBitrate, uint32(bitrate))
		_ = setU32(mt, &mfProfile, 100)
	} else {
		_ = setU32(mt, &mfStride, uint32(w))
	}
	return mt, nil
}

func sequenceHeader(mt uintptr) ([]byte, string) {
	var n uint32
	if call(mt, slotGetBlobSize, uintptr(unsafe.Pointer(&mfSeqHeader)), uintptr(unsafe.Pointer(&n))) != 0 || n == 0 {
		return nil, ""
	}
	buf := make([]byte, n)
	if call(mt, slotGetBlob, uintptr(unsafe.Pointer(&mfSeqHeader)), uintptr(unsafe.Pointer(&buf[0])), uintptr(n), uintptr(unsafe.Pointer(&n))) != 0 {
		return nil, ""
	}
	if desc, codec, ok := avcCFromNALs(annexBSplit(buf)); ok {
		return desc, codec
	}
	return buf, ""
}

func pack64(hi, lo uint32) uint64 {
	return uint64(hi)<<32 | uint64(lo)
}

func setU32(obj uintptr, id *windows.GUID, v uint32) error {
	hr := call(obj, slotSetUINT32, uintptr(unsafe.Pointer(id)), uintptr(v))
	if int32(hr) < 0 {
		return fmt.Errorf("0x%x", uint32(hr))
	}
	return nil
}

func setU64(obj uintptr, id *windows.GUID, v uint64) error {
	hr := call(obj, slotSetUINT64, uintptr(unsafe.Pointer(id)), uintptr(v))
	if int32(hr) < 0 {
		return fmt.Errorf("0x%x", uint32(hr))
	}
	return nil
}

func setGUID(obj uintptr, id, v *windows.GUID) error {
	hr := call(obj, slotSetGUID, uintptr(unsafe.Pointer(id)), uintptr(unsafe.Pointer(v)))
	if int32(hr) < 0 {
		return fmt.Errorf("0x%x", uint32(hr))
	}
	return nil
}

func getU32(obj uintptr, id *windows.GUID, v *uint32) error {
	hr := call(obj, slotGetUINT32, uintptr(unsafe.Pointer(id)), uintptr(unsafe.Pointer(v)))
	if int32(hr) < 0 {
		return fmt.Errorf("0x%x", uint32(hr))
	}
	return nil
}

func codecSet(api uintptr, id *windows.GUID, v uint32) error {
	return codecSetVariant(api, id, varUI4(v))
}

func codecSetVariant(api uintptr, id *windows.GUID, val variant) error {
	hr := call(api, slotCodecSet, uintptr(unsafe.Pointer(id)), uintptr(unsafe.Pointer(&val)))
	if int32(hr) < 0 {
		return fmt.Errorf("0x%x", uint32(hr))
	}
	return nil
}
