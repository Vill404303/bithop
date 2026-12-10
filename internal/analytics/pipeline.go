package analytics

import (
	"context"
	"encoding/json"
	"net/url"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"bithop/internal/storage"
)

type ClickEvent struct {
	OwnerID     string
	Code        string
	Destination string
	Referrer    string
	UserAgent   string
	CacheTier   string
	LatencyUS   int64
	Timestamp   time.Time
}

type StreamEvent struct {
	OwnerID   string         `json:"-"`
	Type      string         `json:"type"`
	Timestamp time.Time      `json:"timestamp"`
	Summary   string         `json:"summary"`
	Code      string         `json:"code,omitempty"`
	CacheTier string         `json:"cache_tier,omitempty"`
	Status    int            `json:"status,omitempty"`
	LatencyUS int64          `json:"latency_us,omitempty"`
	Meta      map[string]any `json:"meta,omitempty"`
}

type LatencyStats struct {
	Samples int   `json:"samples"`
	P50US   int64 `json:"p50_us"`
	P95US   int64 `json:"p95_us"`
	P99US   int64 `json:"p99_us"`
	MaxUS   int64 `json:"max_us"`
}

type Pipeline struct {
	repo         storage.Repository
	flusher      interface{ Flush() error }
	queue        chan ClickEvent
	workers      int
	wg           sync.WaitGroup
	dropped      atomic.Uint64
	processed    atomic.Uint64
	redirectsL1  atomic.Uint64
	redirectsL2  atomic.Uint64
	redirectsOrg atomic.Uint64

	latMu      sync.RWMutex
	latSamples []int64
	latCursor  int
	latFull    bool

	subMu       sync.RWMutex
	subscribers map[string]map[chan []byte]struct{}
	recentMu    sync.RWMutex
	recentEvts  map[string][]StreamEvent
}

const (
	latencyWindowSize = 512
	maxTrackedOwners  = 512
)

func NewPipeline(repo storage.Repository, workers, bufferSize int) *Pipeline {
	if workers < 1 {
		workers = 2
	}
	if bufferSize < 64 {
		bufferSize = 512
	}
	p := &Pipeline{
		repo:        repo,
		queue:       make(chan ClickEvent, bufferSize),
		workers:     workers,
		latSamples:  make([]int64, latencyWindowSize),
		subscribers: make(map[string]map[chan []byte]struct{}),
		recentEvts:  make(map[string][]StreamEvent),
	}
	if f, ok := repo.(interface{ Flush() error }); ok {
		p.flusher = f
	}
	return p
}

func (p *Pipeline) Start(ctx context.Context) {
	for i := 0; i < p.workers; i++ {
		p.wg.Add(1)
		go p.worker()
	}

	if p.flusher != nil {
		p.wg.Add(1)
		go func() {
			defer p.wg.Done()
			ticker := time.NewTicker(3 * time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					_ = p.flusher.Flush()
					return
				case <-ticker.C:
					_ = p.flusher.Flush()
				}
			}
		}()
	}

	go func() {
		<-ctx.Done()
		close(p.queue)
	}()
}

func (p *Pipeline) Wait() {
	p.wg.Wait()
}

// EnqueueClick never blocks the HTTP redirect hot path; if the ring buffer fills under extreme
// load, the click metric is dropped and counted instead of stalling redirects.
func (p *Pipeline) EnqueueClick(ev ClickEvent) bool {
	p.recordLatency(ev.LatencyUS)
	switch ev.CacheTier {
	case "L1":
		p.redirectsL1.Add(1)
	case "L2":
		p.redirectsL2.Add(1)
	default:
		p.redirectsOrg.Add(1)
	}

	select {
	case p.queue <- ev:
		return true
	default:
		p.dropped.Add(1)
		return false
	}
}

func (p *Pipeline) worker() {
	defer p.wg.Done()
	for ev := range p.queue {
		ref := normalizeReferrer(ev.Referrer)
		dev := detectDevice(ev.UserAgent)
		_ = p.repo.RecordClick(ev.Code, storage.ClickRecord{
			Timestamp: ev.Timestamp,
			Referrer:  ref,
			Device:    dev,
			CacheTier: ev.CacheTier,
			LatencyUS: ev.LatencyUS,
		})
		p.processed.Add(1)
		p.Broadcast(StreamEvent{
			OwnerID:   ev.OwnerID,
			Type:      "redirect",
			Timestamp: ev.Timestamp,
			Summary:   "/" + ev.Code + " -> " + hostOnly(ev.Destination),
			Code:      ev.Code,
			CacheTier: ev.CacheTier,
			Status:    302,
			LatencyUS: ev.LatencyUS,
			Meta: map[string]any{
				"referrer": ref,
				"device":   dev,
			},
		})
	}
}

// Broadcast routes events exclusively to subscribers matching ev.OwnerID so one browser session
// never receives another user's link activity or bursts.
func (p *Pipeline) Broadcast(ev StreamEvent) {
	if ev.OwnerID == "" {
		return
	}
	if ev.Timestamp.IsZero() {
		ev.Timestamp = time.Now().UTC()
	}

	p.recentMu.Lock()
	if len(p.recentEvts) > maxTrackedOwners {
		for k := range p.recentEvts {
			if k != ev.OwnerID {
				delete(p.recentEvts, k)
				break
			}
		}
	}
	list := append(p.recentEvts[ev.OwnerID], ev)
	if len(list) > 40 {
		list = list[len(list)-40:]
	}
	p.recentEvts[ev.OwnerID] = list
	p.recentMu.Unlock()

	payload, err := json.Marshal(ev)
	if err != nil {
		return
	}

	p.subMu.RLock()
	for ch := range p.subscribers[ev.OwnerID] {
		select {
		case ch <- payload:
		default:
		}
	}
	p.subMu.RUnlock()
}

func (p *Pipeline) Subscribe(ownerID string) (chan []byte, func()) {
	ch := make(chan []byte, 64)
	p.subMu.Lock()
	if p.subscribers[ownerID] == nil {
		p.subscribers[ownerID] = make(map[chan []byte]struct{})
	}
	p.subscribers[ownerID][ch] = struct{}{}
	p.subMu.Unlock()

	unsub := func() {
		p.subMu.Lock()
		if group := p.subscribers[ownerID]; group != nil {
			delete(group, ch)
			if len(group) == 0 {
				delete(p.subscribers, ownerID)
			}
		}
		p.subMu.Unlock()
	}
	return ch, unsub
}

func (p *Pipeline) SubscriberCount() int {
	p.subMu.RLock()
	defer p.subMu.RUnlock()
	total := 0
	for _, group := range p.subscribers {
		total += len(group)
	}
	return total
}

func (p *Pipeline) OwnerSubscriberCount(ownerID string) int {
	p.subMu.RLock()
	defer p.subMu.RUnlock()
	return len(p.subscribers[ownerID])
}

func (p *Pipeline) RecentEvents(ownerID string) []StreamEvent {
	p.recentMu.RLock()
	defer p.recentMu.RUnlock()
	src := p.recentEvts[ownerID]
	out := make([]StreamEvent, len(src))
	copy(out, src)
	return out
}

func (p *Pipeline) QueueDepth() int {
	return len(p.queue)
}

func (p *Pipeline) Totals() (processed, dropped, l1, l2, origin uint64) {
	return p.processed.Load(), p.dropped.Load(), p.redirectsL1.Load(), p.redirectsL2.Load(), p.redirectsOrg.Load()
}

func (p *Pipeline) recordLatency(us int64) {
	if us < 0 {
		us = 0
	}
	p.latMu.Lock()
	p.latSamples[p.latCursor] = us
	p.latCursor++
	if p.latCursor >= latencyWindowSize {
		p.latCursor = 0
		p.latFull = true
	}
	p.latMu.Unlock()
}

func (p *Pipeline) Latency() LatencyStats {
	p.latMu.RLock()
	n := p.latCursor
	if p.latFull {
		n = latencyWindowSize
	}
	if n == 0 {
		p.latMu.RUnlock()
		return LatencyStats{}
	}
	cp := make([]int64, n)
	copy(cp, p.latSamples[:n])
	p.latMu.RUnlock()

	sort.Slice(cp, func(i, j int) bool { return cp[i] < cp[j] })
	return LatencyStats{
		Samples: n,
		P50US:   percentile(cp, 0.50),
		P95US:   percentile(cp, 0.95),
		P99US:   percentile(cp, 0.99),
		MaxUS:   cp[n-1],
	}
}

func percentile(sorted []int64, q float64) int64 {
	if len(sorted) == 0 {
		return 0
	}
	idx := int(float64(len(sorted)-1) * q)
	if idx < 0 {
		idx = 0
	}
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return sorted[idx]
}

func normalizeReferrer(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "direct"
	}
	if u, err := url.Parse(trimmed); err == nil && u.Hostname() != "" {
		return strings.ToLower(u.Hostname())
	}
	return trimmed
}

func detectDevice(ua string) string {
	lower := strings.ToLower(ua)
	switch {
	case lower == "":
		return "cli/bot"
	case strings.Contains(lower, "curl") || strings.Contains(lower, "go-http-client") || strings.Contains(lower, "wget"):
		return "cli/bot"
	case strings.Contains(lower, "mobile") || strings.Contains(lower, "android") || strings.Contains(lower, "iphone"):
		return "mobile"
	case strings.Contains(lower, "ipad") || strings.Contains(lower, "tablet"):
		return "tablet"
	default:
		return "desktop"
	}
}

func hostOnly(raw string) string {
	if u, err := url.Parse(raw); err == nil && u.Host != "" {
		return u.Host
	}
	return raw
}
