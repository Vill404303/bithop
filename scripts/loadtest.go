//go:build ignore

package main

import (
	"flag"
	"fmt"
	"io"
	"net/http"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

func main() {
	target := flag.String("url", "http://127.0.0.1:8080/go-doc", "target BitHop redirect URL")
	total := flag.Int("n", 1000, "total requests to send")
	concurrency := flag.Int("c", 20, "concurrent workers")
	flag.Parse()

	client := &http.Client{
		Timeout: 5 * time.Second,
		// Do not follow 302 so we benchmark BitHop itself instead of the upstream site.
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
		Transport: &http.Transport{
			MaxIdleConns:        *concurrency * 2,
			MaxIdleConnsPerHost: *concurrency * 2,
		},
	}

	latencies := make([]int64, *total)
	var okCount atomic.Int64
	var errCount atomic.Int64
	var idx atomic.Int64

	start := time.Now()
	var wg sync.WaitGroup
	for w := 0; w < *concurrency; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				i := int(idx.Add(1) - 1)
				if i >= *total {
					return
				}
				t0 := time.Now()
				resp, err := client.Get(*target)
				us := time.Since(t0).Microseconds()
				latencies[i] = us
				if err != nil {
					errCount.Add(1)
					continue
				}
				_, _ = io.Copy(io.Discard, resp.Body)
				_ = resp.Body.Close()
				if resp.StatusCode == http.StatusFound || resp.StatusCode == http.StatusOK {
					okCount.Add(1)
				} else {
					errCount.Add(1)
				}
			}
		}()
	}
	wg.Wait()
	elapsed := time.Since(start)

	sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
	pct := func(q float64) int64 {
		pos := int(float64(len(latencies)-1) * q)
		return latencies[pos]
	}

	rps := float64(*total) / elapsed.Seconds()
	fmt.Printf("Target:      %s\n", *target)
	fmt.Printf("Requests:    %d (%d concurrency)\n", *total, *concurrency)
	fmt.Printf("Duration:    %s\n", elapsed.Round(time.Millisecond))
	fmt.Printf("Throughput:  %.1f req/s\n", rps)
	fmt.Printf("Status OK:   %d | Errors: %d\n", okCount.Load(), errCount.Load())
	fmt.Printf("Latency us:  p50=%d us | p95=%d us | p99=%d us | max=%d us\n",
		pct(0.50), pct(0.95), pct(0.99), latencies[len(latencies)-1])
}
