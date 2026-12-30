//go:build !windows

package server

import (
	"errors"
	"syscall"
)

// missing says whether err, from a listen, means this computer doesn't have
// the address: not its family, or not the address itself.
func missing(err error) bool {
	return errors.Is(err, syscall.EAFNOSUPPORT) || errors.Is(err, syscall.EADDRNOTAVAIL)
}
