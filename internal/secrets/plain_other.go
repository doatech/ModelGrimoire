//go:build !windows

package secrets

// Off Windows secrets are stored as they are, in a file only the user can read,
// as other tools on Linux keep their tokens (docs/security.md, "Secrets").
const scheme = "plain"

func protect(plain []byte) ([]byte, error)  { return plain, nil }
func unprotect(data []byte) ([]byte, error) { return data, nil }
