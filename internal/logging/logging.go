// Package logging sets up the app's log: text lines to a rotating file (and,
// when asked, to the console), the last lines in a ring for the Log panel, and
// secrets redacted before anything is written.
//
// Packages take a *slog.Logger from their constructor and name themselves with
// log.With("component", "queue"). They log URLs through URL, never raw.
package logging

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
)

// Options configure the log.
type Options struct {
	Dir     string    // the folder for grimoire.log; "" logs to Console only
	Debug   bool      // include debug lines
	Console io.Writer // also write here (nil for none)
	Ring    int       // lines kept for the Log panel (default 2000)
}

// Log is the app's logger with its parts.
type Log struct {
	*slog.Logger
	Ring     *Ring
	Redactor *Redactor
	file     *Rotator
}

// New opens the log file and builds the logger.
func New(opts Options) (*Log, error) {
	level := slog.LevelInfo
	if opts.Debug {
		level = slog.LevelDebug
	}
	var outs []io.Writer
	var file *Rotator
	if opts.Dir != "" {
		// Private where the app makes them (0700, 0600): the log names the
		// person's models and folders.
		if err := os.MkdirAll(opts.Dir, 0o700); err != nil {
			return nil, err
		}
		var err error
		file, err = NewRotator(filepath.Join(opts.Dir, "grimoire.log"), 1<<20, 3)
		if err != nil {
			return nil, err
		}
		outs = append(outs, file)
	}
	if opts.Console != nil {
		outs = append(outs, opts.Console)
	}
	size := opts.Ring
	if size <= 0 {
		size = 2000
	}
	ring := NewRing(size)
	red := NewRedactor()
	text := slog.NewTextHandler(io.MultiWriter(outs...), &slog.HandlerOptions{Level: level})
	h := &redactHandler{next: fanout{text, ring.handler(level)}, red: red}
	return &Log{Logger: slog.New(h), Ring: ring, Redactor: red, file: file}, nil
}

// Close flushes and closes the log file.
func (l *Log) Close() error {
	if l.file == nil {
		return nil
	}
	return l.file.Close()
}

// Discard is a logger that drops everything, for tests.
func Discard() *slog.Logger { return slog.New(slog.DiscardHandler) }

// fanout sends each record to every handler that wants it.
type fanout []slog.Handler

func (f fanout) Enabled(ctx context.Context, l slog.Level) bool {
	for _, h := range f {
		if h.Enabled(ctx, l) {
			return true
		}
	}
	return false
}

func (f fanout) Handle(ctx context.Context, r slog.Record) error {
	var first error
	for _, h := range f {
		if h.Enabled(ctx, r.Level) {
			if err := h.Handle(ctx, r.Clone()); err != nil && first == nil {
				first = err
			}
		}
	}
	return first
}

func (f fanout) WithAttrs(attrs []slog.Attr) slog.Handler {
	out := make(fanout, len(f))
	for i, h := range f {
		out[i] = h.WithAttrs(attrs)
	}
	return out
}

func (f fanout) WithGroup(name string) slog.Handler {
	out := make(fanout, len(f))
	for i, h := range f {
		out[i] = h.WithGroup(name)
	}
	return out
}
