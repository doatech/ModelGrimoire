package home

import "io/fs"

// mine says whether the file is the person's own. On Windows the owner isn't
// read: an exe opened from its zip starts in its own temp folder, which is in
// the person's profile. One started with a working folder other users write
// to (a drive root) takes a database found there by its name
// (docs/security.md, "Files on disk").
func mine(fs.FileInfo) bool { return true }
