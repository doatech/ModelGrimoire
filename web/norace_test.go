//go:build !race

package web

// slowdown is how many times longer a wait is: 1 but under the race detector
// (race_test.go).
const slowdown = 1
