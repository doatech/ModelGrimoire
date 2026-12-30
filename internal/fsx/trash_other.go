//go:build !windows && !linux

package fsx

// Elsewhere (development only) nothing goes to a trash: a delete is refused.

func trash([]string) error                { return ErrNoTrash }
func trashHeld([]*Held) ([]string, error) { return nil, ErrNoTrash }
func hasTrash(string) bool                { return false }
func tooLongForTrash(string) bool         { return false }
