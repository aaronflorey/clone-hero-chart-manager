package library

import (
	"errors"

	"golang.org/x/sys/windows"
)

func crossDevice(err error) bool {
	return errors.Is(err, windows.ERROR_NOT_SAME_DEVICE)
}

// transient reports a removal failure that may pass when tried again.
func transient(err error) bool {
	for _, errno := range []windows.Errno{
		windows.ERROR_ACCESS_DENIED, windows.ERROR_SHARING_VIOLATION, windows.ERROR_LOCK_VIOLATION,
		windows.ERROR_BUSY, windows.ERROR_TOO_MANY_OPEN_FILES, windows.ERROR_DIR_NOT_EMPTY,
	} {
		if errors.Is(err, errno) {
			return true
		}
	}
	return false
}
