package selfupdate

// ReleaseKey is the public half of the Ed25519 key the release workflow signs
// SHA256SUMS with, in base64. The private half is held only by that
// workflow, as its environment's secret; `go run ./cmd/release keygen` makes
// a pair. Empty, the build doesn't update itself.
const ReleaseKey = "BGrBoHj1U5E5cp7CRdREl7GfR9OhIjEsb5vpx3C0GrA="

// Releases is where releases are asked for: GitHub's API for the repository.
const Releases = "https://api.github.com/repos/doatech/ModelGrimoire/releases"
