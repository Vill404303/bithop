package cache

import (
	"sync"
	"sync/atomic"
)

type call[T any] struct {
	wg  sync.WaitGroup
	val T
	err error
}

// Singleflight coalesces concurrent cache-miss lookups for the same key so a hot
// uncached short code triggers only one origin read.
type Singleflight[T any] struct {
	mu        sync.Mutex
	inFlight  map[string]*call[T]
	coalesced atomic.Uint64
}

func NewSingleflight[T any]() *Singleflight[T] {
	return &Singleflight[T]{
		inFlight: make(map[string]*call[T]),
	}
}

func (g *Singleflight[T]) Do(key string, fn func() (T, error)) (T, error, bool) {
	g.mu.Lock()
	if c, ok := g.inFlight[key]; ok {
		g.mu.Unlock()
		g.coalesced.Add(1)
		c.wg.Wait()
		return c.val, c.err, true
	}

	c := &call[T]{}
	c.wg.Add(1)
	g.inFlight[key] = c
	g.mu.Unlock()

	c.val, c.err = fn()
	c.wg.Done()

	g.mu.Lock()
	delete(g.inFlight, key)
	g.mu.Unlock()

	return c.val, c.err, false
}

func (g *Singleflight[T]) CoalescedTotal() uint64 {
	return g.coalesced.Load()
}
