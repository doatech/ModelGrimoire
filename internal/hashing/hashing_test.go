package hashing

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/doatech/modelgrimoire/internal/fsx"
)

func pattern(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i % 251)
	}
	return b
}

// sparseFile is a file of size zeros, written only at marks: a large model
// on a disk that doesn't hold it.
func sparseFile(t testing.TB, size int64, marks map[int64]string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "large.safetensors")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	// Marked sparse, as a download's file is: NTFS would fill the gaps
	// before the marks with zeros otherwise.
	if _, err := fsx.Allocate(f, size); err != nil {
		t.Fatal(err)
	}
	for at, s := range marks {
		if _, err := f.WriteAt([]byte(s), at); err != nil {
			t.Fatal(err)
		}
	}
	return path
}

// The values were worked out apart from this code, with Python's hashlib over
// the same bytes.
func TestFingerprintAndAutoV1OfEverySize(t *testing.T) {
	const gib = 1 << 30
	large := int64(5 * gib)
	sparse := sparseFile(t, large, map[int64]string{0: "GGUF", 1<<20 + 5: "autov1", large / 4: "quarter", large / 2: "half",
		large / 4 * 3: "three quarters", large - 100: "the end"})
	for _, tc := range []struct {
		name                string
		data                []byte
		path                string
		size                int64
		fingerprint, autoV1 string
	}{
		{name: "empty", fingerprint: "af5570f5a1810b7af78caf4bc70a660f0df51e42baf91d4de5b2328de0e83dfc", autoV1: "e3b0c442"},
		{name: "under 64 KiB", data: pattern(1000),
			fingerprint: "a596f696db9299c940c4dbdc5184bd859baa40d980cbd1472f0610998da0971d", autoV1: "e3b0c442"},
		{name: "whole up to 320 KiB", data: pattern(5 * window),
			fingerprint: "fb49e991adb83499f9b0567ac8a8c06c658596892758c837c7b424e64844c1ae", autoV1: "e3b0c442"},
		{name: "over 320 KiB, under 1 MiB", data: pattern(700000),
			fingerprint: "80248dd4d66a85877d9f0a1f671460e87b2bd4a592aa25ef4ccd1866ceaf4ee3", autoV1: "e3b0c442"},
		{name: "a part of the AutoV1 window", data: pattern(1050000),
			fingerprint: "b9e05d992f84babe63f40e0d23956bcae643fc74d1accbd7abdff291e258769b", autoV1: "222f9bc5"},
		{name: "large and sparse", path: sparse, size: large,
			fingerprint: "1dbb31f0250428273297d90be234c962ccf2285fbffc7f2e312e0298ed8fa296", autoV1: "d3934c3e"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var r io.ReaderAt = bytes.NewReader(tc.data)
			size := int64(len(tc.data))
			if tc.path != "" {
				f, err := os.Open(tc.path)
				if err != nil {
					t.Fatal(err)
				}
				defer f.Close()
				r, size = f, tc.size
			}
			if got, err := Fingerprint(r, size); err != nil || got != tc.fingerprint {
				t.Errorf("Fingerprint = %s, %v; want %s", got, err, tc.fingerprint)
			}
			if got, err := AutoV1(r, size); err != nil || got != tc.autoV1 {
				t.Errorf("AutoV1 = %s, %v; want %s", got, err, tc.autoV1)
			}
		})
	}
}

// testdata/autov1-window.bin is bytes 1 MiB to 1 MiB + 64 KiB of
// LuisapPleaseShadNO_v1.pt, a hypernetwork of 4,638,009 bytes on Civitai
// (model 3672, version 4054, file 3899), whose AutoV1 Civitai gives as
// E07BA3E6. Only those bytes count for AutoV1; the rest are left as holes.
func TestAutoV1MatchesCivitaisForARecordedFile(t *testing.T) {
	win, err := os.ReadFile("testdata/autov1-window.bin")
	if err != nil || len(win) != window {
		t.Fatalf("%d bytes, %v", len(win), err)
	}
	const size = 4638009
	path := sparseFile(t, size, map[int64]string{autoV1At: string(win)})
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if got, err := AutoV1(f, size); err != nil || got != "e07ba3e6" {
		t.Fatalf("AutoV1 = %s, %v; Civitai says E07BA3E6", got, err)
	}
}

func TestAFileThatShrankIsAnError(t *testing.T) {
	r := bytes.NewReader(pattern(400 << 10))
	if _, err := Fingerprint(r, 2<<20); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("Fingerprint: %v", err)
	}
	if _, err := AutoV1(r, 2<<20); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("AutoV1: %v", err)
	}
}

func TestSHA256OfAFile(t *testing.T) {
	data := pattern(9<<20 + 17) // more than two reads, and a part
	path := filepath.Join(t.TempDir(), "m.safetensors")
	os.WriteFile(path, data, 0o644)
	want := sha256.Sum256(data)
	var reports []int64
	got, err := File(t.Context(), path, func(done int64) { reports = append(reports, done) })
	if err != nil || got != hex.EncodeToString(want[:]) {
		t.Fatalf("File = %s, %v", got, err)
	}
	if len(reports) != 3 || reports[2] != int64(len(data)) {
		t.Fatalf("progress %v", reports)
	}
	if AutoV2(got) != got[:10] || AutoV2("") != "" {
		t.Fatalf("AutoV2 %s", AutoV2(got))
	}
	if empty, err := File(t.Context(), filepath.Join(t.TempDir(), "none"), nil); err == nil {
		t.Fatalf("a missing file hashed: %s", empty)
	}
}

func TestSHA256StopsWhenAsked(t *testing.T) {
	stop := errors.New("stopped")
	ctx, cancel := context.WithCancelCause(context.Background())
	reads := 0
	_, err := SHA256(ctx, bytes.NewReader(pattern(20<<20)), func(int64) {
		if reads++; reads == 2 {
			cancel(stop)
		}
	})
	if !errors.Is(err, stop) || reads != 2 {
		t.Fatalf("%v after %d reads", err, reads)
	}
}

// BenchmarkSHA256 hashes a file from the operating system's cache; the
// budget is 500 MB/s on the reference PC (docs/performance.md).
func BenchmarkSHA256(b *testing.B) {
	path := sparseFile(b, 256<<20, map[int64]string{0: "x"})
	b.SetBytes(256 << 20)
	for b.Loop() {
		if _, err := File(context.Background(), path, nil); err != nil {
			b.Fatal(err)
		}
	}
}

// TestSHA256Budget logs how fast a cached file hashes here, and fails only on a
// gross miss: a shared runner is no measure of the reference PC, where the
// budget is 500 MB/s (docs/performance.md).
func TestSHA256Budget(t *testing.T) {
	if testing.Short() {
		t.Skip("a measurement")
	}
	const size = 128 << 20
	path := sparseFile(t, size, map[int64]string{0: "x"})
	// Once to bring it into the cache, as a download's pages are; then timed.
	if _, err := File(t.Context(), path, nil); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if _, err := File(t.Context(), path, nil); err != nil {
		t.Fatal(err)
	}
	rate := float64(size) / time.Since(start).Seconds() / 1e6
	t.Logf("SHA256: %.0f MB/s (budget 500 MB/s on the reference PC)", rate)
	if rate < 50 {
		t.Fatalf("SHA256 at %.0f MB/s, a tenth of the budget", rate)
	}
}
