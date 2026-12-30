//go:build !windows

package main

import (
	"os"
	"os/signal"
	"syscall"
)

// stopSignals are the signals that stop the app in order: an interrupt, a
// termination and a terminal's hang-up (a dropped SSH session), which would
// otherwise end it at once, nothing closed.
func stopSignals() []os.Signal {
	return stopOn(signal.Ignored(syscall.SIGHUP))
}

// stopOn leaves the hang-up out when it is ignored, as nohup starts a
// program: asking to be told of it would take it back, and the app would
// stop with the terminal it was started to outlive.
func stopOn(hangUpIgnored bool) []os.Signal {
	if hangUpIgnored {
		return []os.Signal{os.Interrupt, syscall.SIGTERM}
	}
	return []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP}
}
