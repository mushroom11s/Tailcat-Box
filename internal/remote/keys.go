package remote

// keyHandler delivers one shortcut key from the controlling computer.
type keyHandler func(code string, down, ctrl, alt bool) error
