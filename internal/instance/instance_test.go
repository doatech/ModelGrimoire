package instance

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSecondAcquireIsRefusedUntilRelease(t *testing.T) {
	dir := t.TempDir()
	l, err := Acquire(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Acquire(dir); !errors.Is(err, ErrHeld) {
		t.Fatalf("second Acquire = %v, want ErrHeld", err)
	}
	want := Info{PID: os.Getpid(), Port: 7788, Token: "tok", Started: time.Unix(1, 0).UTC()}
	if err := l.Publish(want); err != nil {
		t.Fatal(err)
	}
	got, err := Read(dir)
	if err != nil || got != want {
		t.Fatalf("Read = %+v, %v", got, err)
	}
	if err := l.Release(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, infoName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("instance.json should go with the lock")
	}
	l2, err := Acquire(dir)
	if err != nil {
		t.Fatalf("Acquire after Release: %v", err)
	}
	l2.Release()
}
