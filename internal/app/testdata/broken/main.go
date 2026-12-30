// Command broken stands in for a new build that doesn't start: it changes the
// database, as a migration would, then exits before it reports in.
package main

import (
	"os"
	"path/filepath"
)

func main() {
	report := os.Getenv("MODELGRIMOIRE_UPDATE_REPORT")
	if report == "" {
		os.Exit(2)
	}
	data := filepath.Dir(filepath.Dir(report))
	os.WriteFile(filepath.Join(data, "grimoire.db"), []byte("a database only the new build reads"), 0o644)
	os.Exit(3)
}
