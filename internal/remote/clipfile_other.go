//go:build !windows

package remote

func readClipboardFilesOS() ([]clipFile, error) {
	return nil, nil
}

func writeClipboardFilesOS(paths []string) error {
	if len(paths) == 0 {
		return nil
	}
	return ErrInput
}
