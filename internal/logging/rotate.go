package logging

import (
	"fmt"
	"os"
	"sync"
)

// Rotator is a log file that starts afresh when it reaches its size, keeping
// a few earlier files as name.1, name.2, …
type Rotator struct {
	mu     sync.Mutex
	name   string
	max    int64
	keep   int
	f      *os.File // nil after a rotation that couldn't open a new file
	size   int64
	closed bool
}

// NewRotator opens (or continues) the log file name. When a write would take it
// past limit bytes, it is renamed name.1 (name.1 becomes name.2, and so on) and a
// new one started, so at most keep files exist.
func NewRotator(name string, limit int64, keep int) (*Rotator, error) {
	r := &Rotator{name: name, max: limit, keep: max(keep, 1)}
	if err := r.open(); err != nil {
		return nil, err
	}
	return r, nil
}

func (r *Rotator) open() error {
	f, err := os.OpenFile(r.name, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	fi, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}
	r.f, r.size = f, fi.Size()
	return nil
}

func (r *Rotator) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return 0, os.ErrClosed
	}
	// A rotation that couldn't open the new file (a full disk) is tried
	// again with each line, so the log carries on once it can.
	if r.f == nil {
		if err := r.open(); err != nil {
			return 0, err
		}
	}
	if r.size > 0 && r.size+int64(len(p)) > r.max {
		if err := r.rotate(); err != nil {
			return 0, err
		}
	}
	n, err := r.f.Write(p)
	r.size += int64(n)
	return n, err
}

func (r *Rotator) rotate() error {
	// Shift name.(keep-2) → name.(keep-1) … name → name.1; the oldest is
	// replaced. Failures here must not stop logging, so they are ignored and the
	// file is reopened whatever happened: a close that fails lets go of the
	// handle all the same.
	r.f.Close()
	r.f = nil
	for i := r.keep - 1; i >= 1; i-- {
		from := r.name
		if i > 1 {
			from = fmt.Sprintf("%s.%d", r.name, i-1)
		}
		os.Rename(from, fmt.Sprintf("%s.%d", r.name, i))
	}
	if r.keep == 1 {
		os.Remove(r.name)
	}
	return r.open()
}

// Close closes the file.
func (r *Rotator) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closed = true
	if r.f == nil {
		return nil
	}
	err := r.f.Close()
	r.f = nil
	return err
}
