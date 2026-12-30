package fsx

import "os"

// FileKey says which file f is, whatever name it was opened by: on Windows
// its volume's serial number and its file index, elsewhere its device and
// inode, as "<volume>-<index>" in hex. A link or junction gives the key of
// what it leads to, a rename keeps the key, and a copy has another. It is
// how a model moved outside the app is followed, and how a walk that follows
// the person's links never enters a folder twice.
func FileKey(f *os.File) (string, error) { return fileKey(f) }

// PathKey is FileKey of the file or folder at path, through any links.
func PathKey(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	return fileKey(f)
}
