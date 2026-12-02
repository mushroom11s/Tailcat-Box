//go:build windows

package sas

import (
	"fmt"
	"os"
	"os/exec"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
)

const pipeName = `\\.\pipe\tailcat-box-sas`

var (
	sasDLL   = windows.NewLazySystemDLL("sas.dll")
	procSend = sasDLL.NewProc("SendSAS")
)

// HandleArgs runs the system service that is allowed to send Ctrl+Alt+Del.
// A normal launch returns false and the window starts as usual.
func HandleArgs(args []string) bool {
	for _, arg := range args {
		switch arg {
		case "--sas-service":
			_ = svc.Run("TailcatBoxSAS", &handler{})
			return true
		case "--install-sas-service":
			installService()
			return true
		}
	}
	if service, err := svc.IsWindowsService(); err == nil && service {
		_ = svc.Run("TailcatBoxSAS", &handler{})
		return true
	}
	return false
}

var askedInstall atomic.Bool

// Trigger asks the local service to open the Windows security screen.
// The first attempt can ask for administrator approval to install that service.
func Trigger() {
	if deliverSAS() {
		return
	}
	if askedInstall.CompareAndSwap(false, true) {
		promptInstall()
		deadline := time.Now().Add(30 * time.Second)
		for time.Now().Before(deadline) {
			if deliverSAS() {
				return
			}
			time.Sleep(500 * time.Millisecond)
		}
	}
	sendSAS()
}

func deliverSAS() bool {
	if signalPipe() {
		return true
	}
	_ = exec.Command("sc.exe", "start", "TailcatBoxSAS").Run()
	return signalPipe()
}

func promptInstall() {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	verb, _ := windows.UTF16PtrFromString("runas")
	file, _ := windows.UTF16PtrFromString(exe)
	params, _ := windows.UTF16PtrFromString("--install-sas-service")
	_ = windows.ShellExecute(0, verb, file, params, nil, 0)
}

func installService() {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	script := fmt.Sprintf(`sc.exe create TailcatBoxSAS binPath= "\"%s\" --sas-service" start= auto DisplayName= "Tailcat Box" & sc.exe description TailcatBoxSAS "Sends Ctrl+Alt+Del while this computer is being controlled." & sc.exe start TailcatBoxSAS`, exe)
	_ = exec.Command("cmd.exe", "/c", script).Run()
}

func sendSAS() {
	_, _, _ = procSend.Call(0)
}

func signalPipe() bool {
	path, err := windows.UTF16PtrFromString(pipeName)
	if err != nil {
		return false
	}
	h, err := windows.CreateFile(path, windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	payload := []byte("sas")
	var n uint32
	if err = windows.WriteFile(h, payload, &n, nil); err != nil {
		return false
	}
	return n == uint32(len(payload))
}

func pipeSecurity() *windows.SecurityAttributes {
	sd, err := windows.SecurityDescriptorFromString("D:P(A;;GW;;;AU)(A;;GA;;;SY)")
	if err != nil {
		return nil
	}
	return &windows.SecurityAttributes{
		Length:             uint32(unsafe.Sizeof(windows.SecurityAttributes{})),
		SecurityDescriptor: sd,
	}
}
