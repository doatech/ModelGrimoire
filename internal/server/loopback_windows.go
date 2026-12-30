package server

import (
	"errors"
	"syscall"
)

// Winsock's own codes: syscall's EAFNOSUPPORT and EADDRNOTAVAIL are numbers
// Go made up on Windows, which no call there answers.
const (
	wsaeafnosupport  = syscall.Errno(10047)
	wsaeaddrnotavail = syscall.Errno(10049)
)

// missing says whether err, from a listen, means this computer doesn't have
// the address: not its family, or not the address itself.
func missing(err error) bool {
	return errors.Is(err, wsaeafnosupport) || errors.Is(err, wsaeaddrnotavail)
}
