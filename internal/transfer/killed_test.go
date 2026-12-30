package transfer

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/doatech/modelgrimoire/internal/httpx"
	"github.com/doatech/modelgrimoire/internal/testserver"
)

// The child: a download run in a process of its own, until the test kills it.
func TestKilledDownloadChild(t *testing.T) {
	url := os.Getenv("MG_KILL_URL")
	if url == "" {
		t.Skip("run by TestAKilledDownloadResumes")
	}
	size, _ := strconv.ParseInt(os.Getenv("MG_KILL_SIZE"), 10, 64)
	spec := Spec{Path: os.Getenv("MG_KILL_PATH"), Identity: url, Size: size, ETag: os.Getenv("MG_KILL_ETAG"),
		Ranges: true, Connections: 16, Source: direct{url: url}}
	_, err := Run(httpx.AllowLocal(context.Background()), spec, Options{Client: httpx.NewTransfer(httpx.Options{}), Checkpoint: 200 * time.Millisecond})
	t.Fatalf("the child wasn't killed: %v", err)
}

// TestAKilledDownloadResumes kills a process mid-download, as a crash or a
// power cut would end the app, and carries on in another: not a byte is lost,
// and the resume file never claims a byte that isn't on the disk. It fetches
// 256 MiB; MG_KILL_SIZE sets another size (the Long tests workflow runs 10 GB).
func TestAKilledDownloadResumes(t *testing.T) {
	if testing.Short() {
		t.Skip("kills a child process mid-download")
	}
	t.Parallel()
	size := int64(256 * mib)
	if v := os.Getenv("MG_KILL_SIZE"); v != "" && os.Getenv("MG_KILL_URL") == "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		size = n
	}
	s := testserver.New()
	defer s.Close()
	f := s.Add("killed.safetensors", size)
	if size <= 1<<30 {
		f.Set(func(b *testserver.Behaviour) { b.Rate = 4 * mib }) // slow enough to be killed in the middle
	}
	url := s.Plain + "/" + f.Name
	path := filepath.Join(t.TempDir(), f.Name)

	child := exec.Command(os.Args[0], "-test.run=^TestKilledDownloadChild$", "-test.timeout=30m")
	child.Env = append(os.Environ(), "MG_KILL_URL="+url, "MG_KILL_PATH="+path,
		"MG_KILL_SIZE="+strconv.FormatInt(size, 10), "MG_KILL_ETAG="+f.ETag())
	var out bytes.Buffer
	child.Stdout, child.Stderr = &out, &out
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	done := func() int64 {
		r, _ := readResume(ResumePath(path))
		if r == nil {
			return 0
		}
		var n int64
		for _, sp := range r.Spans {
			if sp.Done {
				n += sp.End - sp.Start
			}
		}
		return n
	}
	deadline := time.Now().Add(10 * time.Minute)
	slowed := false
	for done() < size*2/5 {
		// A checkpoint syncs the part file before it writes the resume file:
		// on a fast runner that sync can outlast the download. Past half way
		// the server crawls, so the download can't end before the kill.
		if !slowed && f.Stats().Bytes >= size/2 {
			f.Set(func(b *testserver.Behaviour) { b.Rate = mib })
			slowed = true
		}
		if time.Now().After(deadline) {
			child.Process.Kill()
			t.Fatalf("the child never got 40%% of the way\n%s", out.String())
		}
		// Not too often: on Windows the child can't replace a resume file
		// that is open here.
		time.Sleep(200 * time.Millisecond)
	}
	if err := child.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	child.Wait()
	had := done()
	t.Logf("killed with %d of %d bytes in the resume file", had, size)

	// Every byte the resume file claims is on the disk, and right.
	r, err := readResume(ResumePath(path))
	if err != nil || r == nil {
		t.Fatalf("no resume file after the kill: %v", err)
	}
	checkSpans(t, f, PartPath(path), r.Spans)

	before := f.Stats().Bytes
	f.Set(func(b *testserver.Behaviour) { b.Rate = 0 })
	spec := Spec{Path: path, Identity: url, Size: size, ETag: f.ETag(), Ranges: true, Connections: 16, CheckHash: true,
		Source: direct{url: url}}
	res, err := Run(httpx.AllowLocal(t.Context()), spec, Options{Client: httpx.NewTransfer(httpx.Options{})})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Verify(path); err != nil {
		t.Fatal(err)
	}
	if res.SHA256 != f.SHA256() {
		t.Fatalf("SHA256 %s, want %s", res.SHA256, f.SHA256())
	}
	// What was on the disk wasn't fetched again (give or take the chunks in
	// flight when the child died).
	if again := f.Stats().Bytes - before; again > size-had+16*chunkSize(size) {
		t.Fatalf("resumed from %d of %d bytes, yet fetched %d again", had, size, again)
	}
}

// checkSpans compares the done spans of a resume file with the bytes in part.
func checkSpans(t *testing.T, f *testserver.File, part string, spans []span) {
	t.Helper()
	file, err := os.Open(part)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	got, want := make([]byte, 4*mib), make([]byte, 4*mib)
	seed := f.Seed()
	for _, sp := range spans {
		if !sp.Done {
			continue
		}
		for off := sp.Start; off < sp.End; off += int64(len(got)) {
			n := min(int64(len(got)), sp.End-off)
			if _, err := file.ReadAt(got[:n], off); err != nil && err != io.EOF {
				t.Fatal(err)
			}
			testserver.Fill(seed, off, want[:n])
			if !bytes.Equal(got[:n], want[:n]) {
				t.Fatalf("the resume file claims [%d, %d), but the disk differs near %d", sp.Start, sp.End, off)
			}
		}
	}
}
