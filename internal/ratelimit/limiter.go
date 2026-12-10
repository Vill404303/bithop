package ratelimit

import (
	"math"
	"sync"
	"sync/atomic"
	"time"
)

type Algorithm string

const (
	AlgoTokenBucket   Algorithm = "token_bucket"
	AlgoSlidingWindow Algorithm = "sliding_window"
)

// RedisTokenBucketLua executes an atomic token-bucket check on Redis when scaled horizontally.
const RedisTokenBucketLua = `
local key = KEYS[1]
local capacity = tonumber(ARGV[1])
local rate = tonumber(ARGV[2])
local now = tonumber(ARGV[3])
local data = redis.call("HMGET", key, "tokens", "ts")
local tokens = tonumber(data[1])
local ts = tonumber(data[2])
if tokens == nil then
  tokens = capacity
  ts = now
else
  local elapsed = math.max(0, now - ts) / 1000.0
  tokens = math.min(capacity, tokens + elapsed * rate)
  ts = now
end
local allowed = 0
if tokens >= 1 then
  tokens = tokens - 1
  allowed = 1
end
redis.call("HMSET", key, "tokens", tokens, "ts", ts)
redis.call("PEXPIRE", key, math.ceil((capacity / rate) * 2000))
return {allowed, math.floor(tokens)}
`

type Decision struct {
	Allowed    bool          `json:"allowed"`
	Algorithm  Algorithm     `json:"algorithm"`
	Limit      int           `json:"limit"`
	Remaining  int           `json:"remaining"`
	RetryAfter time.Duration `json:"retry_after_ns"`
	ResetAt    time.Time     `json:"reset_at"`
}

type Policy struct {
	Algorithm Algorithm `json:"algorithm"`
	Capacity  int       `json:"capacity"`
	RefillRPS float64   `json:"refill_rps"`
}

type bucketState struct {
	tokens     float64
	lastRefill time.Time
	windowID   int64
	currCount  int
	prevCount  int
	lastSeen   time.Time
}

type Limiter struct {
	mu       sync.Mutex
	policy   Policy
	buckets  map[string]*bucketState
	nowFunc  func() time.Time
	allowed  atomic.Uint64
	rejected atomic.Uint64
}

func New(capacity int, refillRPS float64, algo Algorithm) *Limiter {
	if capacity < 1 {
		capacity = 10
	}
	if refillRPS <= 0 {
		refillRPS = 5
	}
	if algo != AlgoSlidingWindow {
		algo = AlgoTokenBucket
	}
	return &Limiter{
		policy: Policy{
			Algorithm: algo,
			Capacity:  capacity,
			RefillRPS: refillRPS,
		},
		buckets: make(map[string]*bucketState),
		nowFunc: time.Now,
	}
}

func (l *Limiter) Policy() Policy {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.policy
}

func (l *Limiter) UpdatePolicy(p Policy) Policy {
	l.mu.Lock()
	defer l.mu.Unlock()
	if p.Algorithm != AlgoSlidingWindow {
		p.Algorithm = AlgoTokenBucket
	}
	if p.Capacity < 1 {
		p.Capacity = 1
	}
	if p.Capacity > 500 {
		p.Capacity = 500
	}
	if p.RefillRPS < 0.2 {
		p.RefillRPS = 0.2
	}
	if p.RefillRPS > 500 {
		p.RefillRPS = 500
	}
	l.policy = p
	l.buckets = make(map[string]*bucketState)
	return l.policy
}

func (l *Limiter) Reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if key == "" {
		l.buckets = make(map[string]*bucketState)
		return
	}
	delete(l.buckets, key)
}

func (l *Limiter) Allow(key string) Decision {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.nowFunc()
	l.evictStaleLocked(now)

	p := l.policy
	st, ok := l.buckets[key]
	if !ok {
		st = &bucketState{
			tokens:     float64(p.Capacity),
			lastRefill: now,
			windowID:   now.UnixMilli() / windowDurationMS(p),
			lastSeen:   now,
		}
		l.buckets[key] = st
	}
	st.lastSeen = now

	var dec Decision
	if p.Algorithm == AlgoSlidingWindow {
		dec = evalSlidingWindow(st, p, now)
	} else {
		dec = evalTokenBucket(st, p, now)
	}

	if dec.Allowed {
		l.allowed.Add(1)
	} else {
		l.rejected.Add(1)
	}
	return dec
}

func (l *Limiter) Peek(key string) Decision {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.nowFunc()
	p := l.policy
	st, ok := l.buckets[key]
	if !ok {
		return Decision{
			Allowed:   true,
			Algorithm: p.Algorithm,
			Limit:     p.Capacity,
			Remaining: p.Capacity,
			ResetAt:   now.Add(time.Second),
		}
	}

	// Copy bucket state so peeking never mutates counters.
	cp := *st
	if p.Algorithm == AlgoSlidingWindow {
		return evalSlidingWindow(&cp, p, now)
	}
	return evalTokenBucket(&cp, p, now)
}

func (l *Limiter) Totals() (allowed uint64, rejected uint64) {
	return l.allowed.Load(), l.rejected.Load()
}

func evalTokenBucket(st *bucketState, p Policy, now time.Time) Decision {
	elapsed := now.Sub(st.lastRefill).Seconds()
	if elapsed > 0 {
		st.tokens = math.Min(float64(p.Capacity), st.tokens+elapsed*p.RefillRPS)
		st.lastRefill = now
	}

	if st.tokens >= 1.0 {
		st.tokens -= 1.0
		missing := float64(p.Capacity) - st.tokens
		resetAfter := time.Duration((missing / p.RefillRPS) * float64(time.Second))
		return Decision{
			Allowed:   true,
			Algorithm: AlgoTokenBucket,
			Limit:     p.Capacity,
			Remaining: int(math.Floor(st.tokens)),
			ResetAt:   now.Add(resetAfter),
		}
	}

	need := 1.0 - st.tokens
	retry := time.Duration(math.Ceil((need / p.RefillRPS) * float64(time.Second)))
	if retry < 10*time.Millisecond {
		retry = 10 * time.Millisecond
	}
	return Decision{
		Allowed:    false,
		Algorithm:  AlgoTokenBucket,
		Limit:      p.Capacity,
		Remaining:  0,
		RetryAfter: retry,
		ResetAt:    now.Add(retry),
	}
}

func windowDurationMS(p Policy) int64 {
	// Derive window length from capacity / refillRPS so both algorithms share comparable throughput.
	secs := float64(p.Capacity) / p.RefillRPS
	if secs < 1 {
		secs = 1
	}
	return int64(secs * 1000)
}

func evalSlidingWindow(st *bucketState, p Policy, now time.Time) Decision {
	winMS := windowDurationMS(p)
	nowMS := now.UnixMilli()
	currWin := nowMS / winMS

	switch {
	case currWin == st.windowID:
	case currWin == st.windowID+1:
		st.prevCount = st.currCount
		st.currCount = 0
		st.windowID = currWin
	default:
		st.prevCount = 0
		st.currCount = 0
		st.windowID = currWin
	}

	elapsedInWindow := float64(nowMS%winMS) / float64(winMS)
	weighted := float64(st.prevCount)*(1.0-elapsedInWindow) + float64(st.currCount)
	winEnd := time.UnixMilli((currWin + 1) * winMS)

	if weighted+1.0 <= float64(p.Capacity) {
		st.currCount++
		rem := int(math.Floor(float64(p.Capacity) - (weighted + 1.0)))
		if rem < 0 {
			rem = 0
		}
		return Decision{
			Allowed:   true,
			Algorithm: AlgoSlidingWindow,
			Limit:     p.Capacity,
			Remaining: rem,
			ResetAt:   winEnd,
		}
	}

	retry := time.Until(winEnd)
	if retry < 50*time.Millisecond {
		retry = 50 * time.Millisecond
	}
	return Decision{
		Allowed:    false,
		Algorithm:  AlgoSlidingWindow,
		Limit:      p.Capacity,
		Remaining:  0,
		RetryAfter: retry,
		ResetAt:    winEnd,
	}
}

func (l *Limiter) evictStaleLocked(now time.Time) {
	if len(l.buckets) < 1024 {
		return
	}
	cutoff := now.Add(-5 * time.Minute)
	for k, st := range l.buckets {
		if st.lastSeen.Before(cutoff) {
			delete(l.buckets, k)
		}
	}
}
