//go:build !windows

package library

import (
	"errors"
	"syscall"
)

func crossDevice(err error) bool {
	return errors.Is(err, syscall.EXDEV)
}

// transient reports a removal failure that may pass when tried again.
func transient(err error) bool {
	for _, errno := range []syscall.Errno{syscall.EBUSY, syscall.EMFILE, syscall.ENFILE, syscall.ENOTEMPTY, syscall.EPERM} {
		if errors.Is(err, errno) {
			return true
		}
	}
	return false
}
