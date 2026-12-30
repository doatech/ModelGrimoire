//go:build race

package web

// slowdown is how many times longer a wait is: the race detector makes the
// server's work many times slower (a range of 20,000 models added to a
// collection: 0.2 s, and 8 s with it), not what a test asks of it.
const slowdown = 6
