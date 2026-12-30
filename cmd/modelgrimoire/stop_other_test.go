//go:build !windows

package main

import (
	"os"
	"os/signal"
	"slices"
	"syscall"
	"testing"
)

// A hang-up stops the app as an interrupt does, unless it was started to
// outlive its terminal: asking for an ignored hang-up would take it back.
func TestAHangUpStopsUnlessItIsIgnored(t *testing.T) {
	for _, c := range []struct {
		name    string
		ignored bool
		want    []os.Signal
	}{
		{"a terminal's", false, []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP}},
		{"under nohup", true, []os.Signal{os.Interrupt, syscall.SIGTERM}},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := stopOn(c.ignored); !slices.Equal(got, c.want) {
				t.Fatalf("stops on %v, want %v", got, c.want)
			}
		})
	}
	// As nohup leaves it, the process itself says so.
	signal.Ignore(syscall.SIGHUP)
	defer signal.Reset(syscall.SIGHUP)
	if got := stopSignals(); slices.Contains(got, os.Signal(syscall.SIGHUP)) {
		t.Fatalf("with the hang-up ignored, it stops on %v", got)
	}
}
