//go:build windows

package simmcp

import (
	"errors"
	"syscall"
)

// wsaEADDRINUSE is WSAEADDRINUSE (10048). Go's syscall.EADDRINUSE is an
// invented APPLICATION_ERROR value on Windows and does not match the error net
// returns from bind, so the port auto-increment must also test the socket one.
const wsaEADDRINUSE = syscall.Errno(10048)

// isAddrInUse reports whether a listener failed because the port is taken.
func isAddrInUse(err error) bool {
	return errors.Is(err, syscall.EADDRINUSE) || errors.Is(err, wsaEADDRINUSE)
}
