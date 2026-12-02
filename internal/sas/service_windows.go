//go:build windows

package sas

import (
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
)

type handler struct{}

func (handler) Execute(_ []string, changes <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	status <- svc.Status{State: svc.StartPending}
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		servePipe(stop)
		close(done)
	}()
	status <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	for req := range changes {
		switch req.Cmd {
		case svc.Stop, svc.Shutdown:
			status <- svc.Status{State: svc.StopPending}
			return false, 0
		}
	}
	return false, 0
}

func servePipe(stop <-chan struct{}) {
	for {
		select {
		case <-stop:
			return
		default:
		}
		name, err := windows.UTF16PtrFromString(pipeName)
		if err != nil {
			return
		}
		pipe, err := windows.CreateNamedPipe(
			name,
			windows.PIPE_ACCESS_INBOUND,
			windows.PIPE_TYPE_BYTE|windows.PIPE_READMODE_BYTE|windows.PIPE_WAIT|windows.PIPE_REJECT_REMOTE_CLIENTS,
			1,
			64,
			64,
			200,
			pipeSecurity(),
		)
		if err != nil {
			return
		}
		connect := windows.ConnectNamedPipe(pipe, nil)
		select {
		case <-stop:
			windows.CloseHandle(pipe)
			return
		default:
		}
		if connect == nil || connect == windows.ERROR_PIPE_CONNECTED {
			buf := make([]byte, 8)
			var n uint32
			_ = windows.ReadFile(pipe, buf, &n, nil)
			if n >= 3 && string(buf[:3]) == "sas" {
				sendSAS()
			}
		}
		windows.DisconnectNamedPipe(pipe)
		windows.CloseHandle(pipe)
	}
}
