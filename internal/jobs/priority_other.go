//go:build !windows

package jobs

// lowerPriority does nothing here: the app is developed, not run, on other systems.
func lowerPriority() (end func(), err error) { return func() {}, nil }
