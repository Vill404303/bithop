package ratelimit

import (
	"testing"
	"time"
)

func TestTokenBucketBurstAndRefill(t *testing.T) {
	lim := New(3, 10, AlgoTokenBucket)
	now := time.Unix(1700000000, 0)
	lim.nowFunc = func() time.Time { return now }

	for i := 0; i < 3; i++ {
		if dec := lim.Allow("ip-1"); !dec.Allowed {
			t.Fatalf("request %d should be allowed", i)
		}
	}
	if dec := lim.Allow("ip-1"); dec.Allowed {
		t.Fatal("4th request should be rate limited")
	}

	// Advance 150ms at 10 req/s -> 1.5 tokens refilled.
	now = now.Add(150 * time.Millisecond)
	if dec := lim.Allow("ip-1"); !dec.Allowed {
		t.Fatal("request after refill should be allowed")
	}
	if dec := lim.Allow("ip-1"); dec.Allowed {
		t.Fatal("second request should exceed remaining fractional token")
	}
}

func TestSlidingWindowCounter(t *testing.T) {
	lim := New(4, 2, AlgoSlidingWindow)
	now := time.Unix(1700000000, 0)
	lim.nowFunc = func() time.Time { return now }

	for i := 0; i < 4; i++ {
		if dec := lim.Allow("client-a"); !dec.Allowed {
			t.Fatalf("request %d should pass in sliding window", i)
		}
	}
	if dec := lim.Allow("client-a"); dec.Allowed {
		t.Fatal("5th request should be rejected in sliding window")
	}

	// Window length is capacity/rps = 2s; moving halfway into next window halves previous weight.
	now = now.Add(3 * time.Second)
	if dec := lim.Allow("client-a"); !dec.Allowed {
		t.Fatal("expected capacity to open halfway into next window")
	}
}

func BenchmarkTokenBucketAllow(b *testing.B) {
	lim := New(1000000, 1000000, AlgoTokenBucket)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = lim.Allow("bench-ip")
	}
}
