package store

import (
	"errors"

	"modernc.org/sqlite"
)

// SQLite's primary result codes (sqlite.org/rescode.html) for a file it
// can't read as a database, and for one it has no room to write to.
const (
	sqliteCorrupt = 11
	sqliteFull    = 13
	sqliteNotADB  = 26
)

// Damaged says whether err is SQLite's for a file that is no database it can
// read: not one at all, or one whose pages no longer hold together.
func Damaged(err error) bool {
	c := resultCode(err)
	return c == sqliteCorrupt || c == sqliteNotADB
}

// Full says whether err is SQLite's for a database it has no room to write
// to: the drive is full.
func Full(err error) bool { return resultCode(err) == sqliteFull }

// resultCode is the primary result code of an error SQLite gave, -1 for any
// other error.
func resultCode(err error) int {
	if e, ok := errors.AsType[*sqlite.Error](err); ok {
		return e.Code() & 0xff
	}
	return -1
}
