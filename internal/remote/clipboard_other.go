//go:build !windows

package remote

import (
	"bytes"
	"os/exec"
	"runtime"
)

func readClipboardOS() (string, error) {
	cmd := clipboardCommand(false)
	if cmd == nil {
		return "", ErrInput
	}
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return string(bytes.TrimRight(out, "\r\n")), nil
}

func writeClipboardOS(text string) error {
	cmd := clipboardCommand(true)
	if cmd == nil {
		return ErrInput
	}
	cmd.Stdin = bytes.NewBufferString(text)
	return cmd.Run()
}

func clipboardCommand(write bool) *exec.Cmd {
	if runtime.GOOS == "darwin" {
		if write {
			return exec.Command("pbcopy")
		}
		return exec.Command("pbpaste")
	}
	if write {
		if path, err := exec.LookPath("wl-copy"); err == nil {
			return exec.Command(path)
		}
		if path, err := exec.LookPath("xclip"); err == nil {
			return exec.Command(path, "-selection", "clipboard")
		}
		return nil
	}
	if path, err := exec.LookPath("wl-paste"); err == nil {
		return exec.Command(path, "--no-newline")
	}
	if path, err := exec.LookPath("xclip"); err == nil {
		return exec.Command(path, "-selection", "clipboard", "-o")
	}
	return nil
}
