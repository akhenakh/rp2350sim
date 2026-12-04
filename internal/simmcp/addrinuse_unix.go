//go:build !windows

package simmcp

import (
	"errors"
	"syscall"
)

// isAddrInUse reports whether a listener failed because the port is taken.
func isAddrInUse(err error) bool {
	return errors.Is(err, syscall.EADDRINUSE)
}
