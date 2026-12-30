package transfer

import (
	"bufio"
	"context"
	"crypto/sha256"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/doatech/modelgrimoire/internal/httpx"
	"github.com/doatech/modelgrimoire/internal/testserver"
)

// TestServeForBenchmark is the benchmark's server, in a process of its own so
// its work isn't counted as ours.
func TestServeForBenchmark(t *testing.T) {
	size, _ := strconv.ParseInt(os.Getenv("MG_SERVE_SIZE"), 10, 64)
	if size == 0 {
		t.Skip("run by BenchmarkTransfer")
	}
	s := testserver.New()
	defer s.Close()
	f := s.Add("bench.bin", size)
	os.Stdout.WriteString(s.Plain + "/" + f.Name + " " + f.ETag() + "\n")
	time.Sleep(time.Hour) // until the benchmark kills it
}

// BenchmarkTransfer fetches 512 MiB over 16 connections from a test server
// in another process, and reports our CPU per 100 MB: at 100 MB/s that is
// the share of one core (docs/performance.md budgets 15 %, hashing aside).
// It also reports what hashing alone and writing the file alone cost here,
// since the file system's share differs from disk to disk: the budget is
// checked on the reference PC.
func BenchmarkTransfer(b *testing.B) {
	const size = 512 << 20
	srv := exec.Command(os.Args[0], "-test.run=^TestServeForBenchmark$", "-test.timeout=1h")
	srv.Env = append(os.Environ(), "MG_SERVE_SIZE="+strconv.Itoa(size))
	out, err := srv.StdoutPipe()
	if err != nil {
		b.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		b.Fatal(err)
	}
	defer func() { srv.Process.Kill(); srv.Wait() }()
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		b.Fatal(err)
	}
	url, etag, _ := strings.Cut(strings.TrimSpace(line), " ")

	// What hashing costs on its own, to take it off.
	buf := make([]byte, 4<<20)
	hashStart := cpuTime()
	h := sha256.New()
	for range size / len(buf) {
		h.Write(buf)
	}
	hashCPU := cpuTime() - hashStart

	dir := b.TempDir()
	// What the file system costs on its own: the same writes, from memory.
	writeStart := cpuTime()
	wf, err := os.Create(filepath.Join(dir, "write-only"))
	if err != nil {
		b.Fatal(err)
	}
	buf = buf[:1<<20]
	for off := int64(0); off < size; off += int64(len(buf)) {
		wf.WriteAt(buf, off)
	}
	wf.Sync()
	wf.Close()
	os.Remove(wf.Name())
	writeCPU := cpuTime() - writeStart

	opts := Options{Client: httpx.NewTransfer(httpx.Options{})}
	b.SetBytes(size)
	b.ResetTimer()
	start := cpuTime()
	for i := 0; b.Loop(); i++ {
		path := filepath.Join(dir, "bench-"+strconv.Itoa(i))
		spec := Spec{Path: path, Identity: url, Size: size, ETag: etag, Ranges: true, Connections: 16, Source: direct{url: url}}
		if _, err := Run(httpx.AllowLocal(context.Background()), spec, opts); err != nil {
			b.Fatal(err)
		}
		os.Remove(path)
	}
	per100MB := (cpuTime() - start).Seconds() / float64(b.N) / (size / 100e6)
	hash, write := hashCPU.Seconds()/(size/100e6), writeCPU.Seconds()/(size/100e6)
	b.ReportMetric(per100MB*100, "%core@100MB/s")
	b.ReportMetric((per100MB-hash)*100, "%core-nohash")
	b.ReportMetric(write*100, "%core-fs")
}
