//go:build !windows && !linux

package fsx

func driveKind(string) string { return "" }
