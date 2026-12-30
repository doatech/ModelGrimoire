// Package instance keeps one running app per data folder, and lets a second
// launch reach the first to hand over its arguments.
//
// The lock is an open file that the operating system releases when the process
// ends, however it ends, so a crash never leaves a stale lock. The running app
// publishes its port and token in instance.json, readable only by the person.
package instance

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/doatech/modelgrimoire/internal/fsx"
)

// ErrHeld means another process holds the data folder.
var ErrHeld = errors.New("another copy of Model Grimoire is using this data folder")

const (
	lockName = "instance.lock"
	infoName = "instance.json"
)

// Info is what a second launch needs to reach the running app.
type Info struct {
	PID     int       `json:"pid"`
	Port    int       `json:"port"`
	Token   string    `json:"token"`
	Started time.Time `json:"started"`
}

// Lock is the held data folder.
type Lock struct {
	dir string
	f   *os.File
}

// Acquire takes the lock on dir, or returns ErrHeld.
func Acquire(dir string) (*Lock, error) {
	f, err := lockFile(filepath.Join(dir, lockName))
	if err != nil {
		return nil, err
	}
	return &Lock{dir: dir, f: f}, nil
}

// Publish writes the running app's address for later launches.
func (l *Lock) Publish(info Info) error {
	b, err := json.Marshal(info)
	if err != nil {
		return err
	}
	return fsx.WritePrivateAtomic(filepath.Join(l.dir, infoName), b)
}

// Unpublish withdraws the address, so later launches wait for the lock
// instead of handing over to an app that is stopping.
func (l *Lock) Unpublish() error {
	if err := os.Remove(filepath.Join(l.dir, infoName)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// Release removes the published address and lets go of the lock.
func (l *Lock) Release() error {
	os.Remove(filepath.Join(l.dir, infoName))
	return l.f.Close()
}

// Read returns the running app's address from dir.
func Read(dir string) (Info, error) {
	var info Info
	b, err := os.ReadFile(filepath.Join(dir, infoName))
	if err != nil {
		return info, err
	}
	err = json.Unmarshal(b, &info)
	return info, err
}
