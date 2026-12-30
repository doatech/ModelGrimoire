//go:build !windows

package transfer

func isDiskFull(error) bool { return false }
