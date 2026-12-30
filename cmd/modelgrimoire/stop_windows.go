package main

import (
	"os"
	"syscall"
)

// stopSignals are the signals that stop the app in order: Ctrl+C, and the
// console's close and the session's end, which Go tells as a termination.
func stopSignals() []os.Signal {
	return []os.Signal{os.Interrupt, syscall.SIGTERM}
}
