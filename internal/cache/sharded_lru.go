package cache

import (
	"container/list"
	"hash/fnv"
	"sync"
	"sync/atomic"
	"time"
)

const shardCount = 16

type entry[V any] struct {
	key       string
	value     V
	expiresAt time.Time
}

type lruShard[V any] struct {
	mu       sync.Mutex
	capacity int
	ll       *list.List
	items    map[string]*list.Element
}

func newLRUShard[V any](capacity int) *lruShard[V] {
	if capacity < 1 {
		capacity = 1
	}
	return &lruShard[V]{
		capacity: capacity,
		ll:       list.New(),
		items:    make(map[string]*list.Element, capacity),
	}
}

// ShardedLRU partitions keys across 16 lock-striped LRU shards to reduce mutex contention
// on hot redirect paths.
type ShardedLRU[V any] struct {
	shards    [shardCount]*lruShard[V]
	ttl       time.Duration
	hits      atomic.Uint64
	misses    atomic.Uint64
	evictions atomic.Uint64
}

type Stats struct {
	Hits      uint64  `json:"hits"`
	Misses    uint64  `json:"misses"`
	Evictions uint64  `json:"evictions"`
	Size      int     `json:"size"`
	Capacity  int     `json:"capacity"`
	HitRatio  float64 `json:"hit_ratio"`
}

func NewShardedLRU[V any](totalCapacity int, ttl time.Duration) *ShardedLRU[V] {
	if totalCapacity < shardCount {
		totalCapacity = shardCount
	}
	perShard := totalCapacity / shardCount
	if totalCapacity%shardCount != 0 {
		perShard++
	}
	c := &ShardedLRU[V]{ttl: ttl}
	for i := 0; i < shardCount; i++ {
		c.shards[i] = newLRUShard[V](perShard)
	}
	return c
}

func (c *ShardedLRU[V]) shardFor(key string) *lruShard[V] {
	h := fnv.New32a()
	_, _ = h.Write([]byte(key))
	return c.shards[h.Sum32()%shardCount]
}

func (c *ShardedLRU[V]) Get(key string) (V, bool) {
	var zero V
	sh := c.shardFor(key)
	sh.mu.Lock()
	elem, ok := sh.items[key]
	if !ok {
		sh.mu.Unlock()
		c.misses.Add(1)
		return zero, false
	}
	ent := elem.Value.(*entry[V])
	if !ent.expiresAt.IsZero() && time.Now().After(ent.expiresAt) {
		sh.ll.Remove(elem)
		delete(sh.items, key)
		sh.mu.Unlock()
		c.misses.Add(1)
		c.evictions.Add(1)
		return zero, false
	}
	sh.ll.MoveToFront(elem)
	val := ent.value
	sh.mu.Unlock()
	c.hits.Add(1)
	return val, true
}

func (c *ShardedLRU[V]) Set(key string, val V, ttl time.Duration) {
	if ttl <= 0 {
		ttl = c.ttl
	}
	var exp time.Time
	if ttl > 0 {
		exp = time.Now().Add(ttl)
	}

	sh := c.shardFor(key)
	sh.mu.Lock()
	if elem, ok := sh.items[key]; ok {
		ent := elem.Value.(*entry[V])
		ent.value = val
		ent.expiresAt = exp
		sh.ll.MoveToFront(elem)
		sh.mu.Unlock()
		return
	}

	ent := &entry[V]{key: key, value: val, expiresAt: exp}
	elem := sh.ll.PushFront(ent)
	sh.items[key] = elem

	if sh.ll.Len() > sh.capacity {
		oldest := sh.ll.Back()
		if oldest != nil {
			oldEnt := oldest.Value.(*entry[V])
			sh.ll.Remove(oldest)
			delete(sh.items, oldEnt.key)
			c.evictions.Add(1)
		}
	}
	sh.mu.Unlock()
}

func (c *ShardedLRU[V]) Delete(key string) {
	sh := c.shardFor(key)
	sh.mu.Lock()
	if elem, ok := sh.items[key]; ok {
		sh.ll.Remove(elem)
		delete(sh.items, key)
	}
	sh.mu.Unlock()
}

func (c *ShardedLRU[V]) Stats() Stats {
	size := 0
	capacity := 0
	for i := 0; i < shardCount; i++ {
		sh := c.shards[i]
		sh.mu.Lock()
		size += sh.ll.Len()
		capacity += sh.capacity
		sh.mu.Unlock()
	}
	hits := c.hits.Load()
	misses := c.misses.Load()
	ratio := 0.0
	if total := hits + misses; total > 0 {
		ratio = float64(hits) / float64(total)
	}
	return Stats{
		Hits:      hits,
		Misses:    misses,
		Evictions: c.evictions.Load(),
		Size:      size,
		Capacity:  capacity,
		HitRatio:  ratio,
	}
}
