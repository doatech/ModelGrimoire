package transfer

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/doatech/modelgrimoire/internal/httpx"
)

// redirected is a Source for a link that answers with a redirect to the
// bytes, as Hugging Face's resolve links do: each Link asks it again, so a
// signed link that expires is replaced.
type redirected struct {
	url    string
	client Client
}

func (r redirected) Link(ctx context.Context) (Link, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, r.url, nil)
	if err != nil {
		return Link{}, err
	}
	resp, err := r.client.Do(req)
	if err != nil {
		return Link{}, err
	}
	resp.Body.Close()
	to := resp.Header.Get("Location")
	if resp.StatusCode/100 != 3 || to == "" {
		return Link{}, fmt.Errorf("%s answered %d, not a redirect", r.url, resp.StatusCode)
	}
	return Link{URL: to}, nil
}

// TestCDNBudget downloads a large file from Hugging Face's CDN over 16
// connections, alone and then two at once (docs/performance.md: it fills
// 1 Gbit/s, ≥ 110 MB/s), and logs the speed, our CPU and our memory. It
// needs the network, so it runs only where MG_BUDGETS and MG_CDN_URL are set,
// as the Budgets workflow does; MG_CDN_URL is a resolve link whose redirect
// says the file's size and SHA256. It fails only on a gross miss.
func TestCDNBudget(t *testing.T) {
	link := os.Getenv("MG_CDN_URL")
	if testing.Short() || os.Getenv("MG_BUDGETS") == "" || link == "" {
		t.Skip("a download from the internet; set MG_BUDGETS=1 and MG_CDN_URL to a Hugging Face resolve link")
	}
	client := httpx.NewTransfer(httpx.Options{})
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodHead, link, nil)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	size, _ := strconv.ParseInt(resp.Header.Get("X-Linked-Size"), 10, 64)
	sum := strings.Trim(resp.Header.Get("X-Linked-Etag"), `"`)
	if size <= 0 || len(sum) != 64 {
		t.Fatalf("%s answered %d without its size and SHA256", link, resp.StatusCode)
	}
	dir := t.TempDir()
	src := redirected{url: link, client: client}

	var peak uint64
	done := make(chan struct{})
	sampled := make(chan struct{})
	go func() { // the most memory the runtime holds while the files arrive
		defer close(sampled)
		var m runtime.MemStats
		for {
			select {
			case <-done:
				return
			case <-time.After(100 * time.Millisecond):
				runtime.ReadMemStats(&m)
				peak = max(peak, m.Sys-m.HeapReleased)
			}
		}
	}()
	fetch := func(n int) time.Duration {
		t.Helper()
		var wg sync.WaitGroup
		errs := make([]error, n)
		start := time.Now()
		for i := range n {
			wg.Go(func() {
				path := filepath.Join(dir, "cdn-"+strconv.Itoa(i))
				spec := Spec{Path: path, Identity: link, Size: size, SHA256: sum, CheckHash: true, Ranges: true, Connections: 16, Source: src}
				_, errs[i] = Run(t.Context(), spec, Options{Client: client})
				os.Remove(path)
			})
		}
		wg.Wait()
		for _, err := range errs {
			if err != nil {
				t.Fatal(err)
			}
		}
		return time.Since(start)
	}

	cpu := cpuTime()
	alone := fetch(1)
	cpu = cpuTime() - cpu
	rate := float64(size) / alone.Seconds() / 1e6
	t.Logf("one download of %.2f GB, 16 connections: %v, %.0f MB/s (budget ≥ 110 MB/s); our CPU %.0f %% of one core at that speed, hashing included",
		float64(size)/1e9, alone.Round(100*time.Millisecond), rate, cpu.Seconds()/alone.Seconds()*100)
	both := fetch(2)
	close(done)
	<-sampled
	t.Logf("two downloads at once: %v, %.0f MB/s together; the runtime held at most %d MB (budget 200 MB with a scan, for the app)",
		both.Round(100*time.Millisecond), 2*float64(size)/both.Seconds()/1e6, peak>>20)
	if rate < 11 {
		t.Errorf("%.0f MB/s, a tenth of the budget", rate)
	}
}
