package remote

// readClipboardText and writeClipboardText are replaced in tests.
var (
	readClipboardText  = readClipboardOS
	writeClipboardText = writeClipboardOS
)
