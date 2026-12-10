//go:build !windows

package neterr

import (
	"errors"
	"syscall"
)

// отказВСоединении на Unix: одного ECONNREFUSED достаточно.
func отказВСоединении(err error) bool {
	return err != nil && errors.Is(err, syscall.ECONNREFUSED)
}

// обрывСоединении на Unix: сброс соединения или разрыв канала.
func обрывСоединении(err error) bool {
	if err == nil {
		return false
	}
	return errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE)
}
