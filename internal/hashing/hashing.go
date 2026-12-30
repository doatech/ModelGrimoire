// Package hashing says which file a model is by its bytes (docs/spec.md, § 6
// "Folders and scanning").
//
// A fingerprint and Civitai's AutoV1 read a few slices of a file, so the scan
// can afford them for every new file. A full SHA256 reads all of it, so it is
// computed only when needed, one file at a time, as a disk job (jobs runs
// those at background priority). Nothing here knows about the library: it
// takes readers and paths, and answers lower-case hex.
package hashing

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"sync"

	"github.com/doatech/modelgrimoire/internal/fsx"
)

// window is what a fingerprint reads at each of its places, and AutoV1 at
// 1 MiB.
const window = 64 << 10

// autoV1At is where AutoV1 reads.
const autoV1At = 1 << 20

// Fingerprint is the SHA256 of a file's size (8 bytes, little-endian) and the
// 64 KiB at its start, ¼, ½, ¾ and end. A file of 320 KiB or less, which those
// would cover, is read whole. It never reads more than 320 KiB.
func Fingerprint(r io.ReaderAt, size int64) (string, error) {
	h := sha256.New()
	h.Write(binary.LittleEndian.AppendUint64(nil, uint64(size)))
	if size <= 5*window {
		buf := make([]byte, size)
		if err := readAt(r, buf, 0); err != nil {
			return "", err
		}
		h.Write(buf)
		return hex.EncodeToString(h.Sum(nil)), nil
	}
	buf := make([]byte, window)
	for _, at := range []int64{0, size / 4, size / 2, size / 4 * 3, size - window} {
		if err := readAt(r, buf, at); err != nil {
			return "", err
		}
		h.Write(buf)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// AutoV1 is Civitai's quick hash, which was A1111's model hash: the SHA256 of
// the 64 KiB at 1 MiB, its first 8 hex. A shorter file hashes what it has
// there (nothing, for one under 1 MiB), as A1111 did.
func AutoV1(r io.ReaderAt, size int64) (string, error) {
	buf := make([]byte, min(max(size-autoV1At, 0), window))
	if err := readAt(r, buf, autoV1At); err != nil {
		return "", err
	}
	sum := sha256.Sum256(buf)
	return hex.EncodeToString(sum[:4]), nil
}

// readAt fills buf from off, or fails: a file that ends early has changed
// since its size was read.
func readAt(r io.ReaderAt, buf []byte, off int64) error {
	if len(buf) == 0 {
		return nil
	}
	n, err := r.ReadAt(buf, off)
	if n == len(buf) {
		return nil
	}
	if err == nil || errors.Is(err, io.EOF) {
		err = io.ErrUnexpectedEOF
	}
	return fmt.Errorf("reading %d bytes at %d: %w", len(buf), off, err)
}

// chunk is how much a full hash reads at a time.
const chunk = 4 << 20

// buffers are full hashes' read buffers, reused from file to file.
var buffers = sync.Pool{New: func() any { b := make([]byte, chunk); return &b }}

// SHA256 is the SHA256 of everything r holds. It stops when ctx ends,
// answering why, and tells progress (when not nil) how many bytes it has read
// after each read.
func SHA256(ctx context.Context, r io.Reader, progress func(done int64)) (string, error) {
	bp := buffers.Get().(*[]byte)
	defer buffers.Put(bp)
	buf := *bp
	h := sha256.New()
	var done int64
	for {
		if ctx.Err() != nil {
			return "", context.Cause(ctx)
		}
		n, err := io.ReadFull(r, buf)
		h.Write(buf[:n])
		done += int64(n)
		if n > 0 && progress != nil {
			progress(done)
		}
		switch {
		case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
			return hex.EncodeToString(h.Sum(nil)), nil
		case err != nil:
			return "", err
		}
	}
}

// File is the SHA256 of the file at path.
func File(ctx context.Context, path string, progress func(done int64)) (string, error) {
	f, err := fsx.OpenRead(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	return SHA256(ctx, f, progress)
}

// AutoV2 is Civitai's AutoV2 of a SHA256: its first 10 hex.
func AutoV2(sha256 string) string {
	if len(sha256) < 10 {
		return ""
	}
	return sha256[:10]
}
