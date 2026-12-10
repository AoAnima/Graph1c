//go:build windows

package neterr

import (
	"errors"
	"syscall"
)

// wsaECONNREFUSED — WSAECONNREFUSED (10061). В syscall этой константы нет:
// там есть только переносимый ECONNREFUSED с искусственным значением.
const wsaECONNREFUSED = syscall.Errno(10061)

// отказВСоединении проверяет и переносимый ECONNREFUSED, и настоящий
// WSAECONNREFUSED, который приходит от dial на Windows.
func отказВСоединении(err error) bool {
	if err == nil {
		return false
	}
	return errors.Is(err, syscall.ECONNREFUSED) ||
		errors.Is(err, wsaECONNREFUSED)
}

// обрывСоединении покрывает сброс и аварийное закрытие соединения Windows.
func обрывСоединении(err error) bool {
	if err == nil {
		return false
	}
	return errors.Is(err, syscall.ECONNRESET) ||
		errors.Is(err, syscall.WSAECONNRESET) ||
		errors.Is(err, syscall.WSAECONNABORTED) ||
		errors.Is(err, syscall.EPIPE)
}
