// Package version holds the program's version, the one place it is written down.
package version

// Version is set at release build time with
// -ldflags "-X github.com/doatech/modelgrimoire/internal/version.Version=1.2.3",
// from the tag being released.
var Version = "0.0.0-dev"
