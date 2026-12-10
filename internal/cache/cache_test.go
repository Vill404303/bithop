package cache

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestShardedLRUGetSetEvictAndTTL(t *testing.T) {
	c := NewShardedLRU[string](32, 80*time.Millisecond)
	c.Set("alpha", "https://example.com/a", 0)

	got, ok := c.Get("alpha")
	if !ok || got != "https://example.com/a" {
		t.Fatalf("expected hit for alpha, got ok=%v val=%q", ok, got)
	}

	time.Sleep(110 * time.Millisecond)
	if _, ok := c.Get("alpha"); ok {
		t.Fatal("expected alpha to expire after TTL")
	}

	for i := 0; i < 200; i++ {
		c.Set(fmt.Sprintf("key-%d", i), "v", time.Minute)
	}
	stats := c.Stats()
	if stats.Evictions == 0 {
		t.Fatal("expected LRU evictions once shard capacity was exceeded")
	}
}

func TestSingleflightCoalescesConcurrentMisses(t *testing.T) {
	sf := NewSingleflight[string]()
	var originCalls atomic.Int32

	const concurrency = 25
	var wg sync.WaitGroup
	results := make([]string, concurrency)

	for i := 0; i < concurrency; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			val, err, _ := sf.Do("hot-link", func() (string, error) {
				originCalls.Add(1)
				time.Sleep(25 * time.Millisecond)
				return "https://go.dev", nil
			})
			if err != nil {
				t.Errorf("unexpected error: %v", err)
			}
			results[idx] = val
		}(i)
	}
	wg.Wait()

	if calls := originCalls.Load(); calls != 1 {
		t.Fatalf("expected 1 origin call, got %d", calls)
	}
	if sf.CoalescedTotal() == 0 {
		t.Fatal("expected coalesced count > 0")
	}
	for i, res := range results {
		if res != "https://go.dev" {
			t.Fatalf("worker %d got unexpected result %q", i, res)
		}
	}
}

func BenchmarkShardedLRUGetHit(b *testing.B) {
	c := NewShardedLRU[string](4096, time.Minute)
	c.Set("hot123", "https://example.com", time.Minute)
	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			_, _ = c.Get("hot123")
		}
	})
}
