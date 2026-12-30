//go:build !windows && !linux

package fsx

import "testing"

func setTrash(t *testing.T)              { t.Skip("no trash on this system") }
func trashed(*testing.T, string, string) {}
