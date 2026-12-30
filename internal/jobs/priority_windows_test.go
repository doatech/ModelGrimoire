package jobs

import (
	"errors"
	"testing"

	"golang.org/x/sys/windows"
)

func TestDiskJobsRunAtBackgroundPriority(t *testing.T) {
	end, err := lowerPriority()
	if err != nil {
		t.Fatal(err)
	}
	// Windows refuses to begin background mode twice on one thread, which
	// shows the first call took.
	const errorThreadModeAlreadyBackground = windows.Errno(400)
	if err := setThreadPriority(threadModeBackgroundBegin); !errors.Is(err, errorThreadModeAlreadyBackground) {
		t.Fatalf("a second begin: %v; want ERROR_THREAD_MODE_ALREADY_BACKGROUND", err)
	}
	end()
	end2, err := lowerPriority()
	if err != nil {
		t.Fatalf("after end, background mode begins again: %v", err)
	}
	end2()
}
