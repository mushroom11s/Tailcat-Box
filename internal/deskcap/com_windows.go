//go:build windows

package deskcap

import (
	"fmt"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

func vfunc(obj uintptr, slot int) uintptr {
	vt := *(*uintptr)(unsafe.Pointer(obj))
	return *(*uintptr)(unsafe.Pointer(vt + uintptr(slot)*unsafe.Sizeof(uintptr(0))))
}

func call(obj uintptr, slot int, args ...uintptr) uintptr {
	all := make([]uintptr, 0, 1+len(args))
	all = append(all, obj)
	all = append(all, args...)
	r, _, _ := syscall.SyscallN(vfunc(obj, slot), all...)
	return r
}

func release(obj uintptr) {
	if obj != 0 {
		call(obj, 2)
	}
}

func query(obj uintptr, iid *windows.GUID) (uintptr, error) {
	var out uintptr
	hr := call(obj, 0, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out)))
	if int32(hr) < 0 || out == 0 {
		return 0, fmt.Errorf("0x%x", uint32(hr))
	}
	return out, nil
}

func guid(d1 uint32, d2, d3 uint16, d4 ...byte) windows.GUID {
	var g windows.GUID
	g.Data1 = d1
	g.Data2 = d2
	g.Data3 = d3
	copy(g.Data4[:], d4)
	return g
}

type variant struct {
	vt   uint16
	r1   uint16
	r2   uint16
	r3   uint16
	data uint64
	pad  uint64
}

func varUI4(v uint32) variant {
	return variant{vt: 19, data: uint64(v)}
}

func varBool(on bool) variant {
	if !on {
		return variant{vt: 11}
	}
	return variant{vt: 11, data: 0xFFFF}
}
