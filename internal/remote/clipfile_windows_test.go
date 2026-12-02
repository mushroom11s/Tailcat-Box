//go:build windows

package remote

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

func TestParseDropBytesReadsWidePaths(t *testing.T) {
	path := `C:\temp\note.txt`
	units, err := windows.UTF16FromString(path)
	if err != nil {
		t.Fatal(err)
	}
	raw := make([]byte, 20+len(units)*2+2)
	binary.LittleEndian.PutUint32(raw[0:], 20)
	binary.LittleEndian.PutUint32(raw[16:], 1)
	for i, unit := range units {
		binary.LittleEndian.PutUint16(raw[20+i*2:], unit)
	}
	got := parseDropBytes(raw)
	if len(got) != 1 || got[0] != path {
		t.Fatalf("%#v", got)
	}
}

func TestReadClipboardFilesRoundTrip(t *testing.T) {
	before, _ := readClipboardFilesOS()
	text, _ := readClipboardOS()
	t.Cleanup(func() {
		if len(before) > 0 {
			paths := make([]string, 0, len(before))
			for _, file := range before {
				if file.Path != "" {
					paths = append(paths, file.Path)
				}
			}
			if len(paths) > 0 {
				_ = writeClipboardFilesOS(paths)
				return
			}
		}
		if text != "" {
			_ = writeClipboardOS(text)
		}
	})
	dir := t.TempDir()
	path := filepath.Join(dir, "note.txt")
	if err := os.WriteFile(path, []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeClipboardFilesOS([]string{path}); err != nil {
		t.Fatal(err)
	}
	got, err := readClipboardFilesOS()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Name != "note.txt" || got[0].Size != 2 || got[0].Path != path {
		t.Fatalf("%#v", got)
	}
}
