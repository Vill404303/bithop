package metrics

import (
	"fmt"
	"net/http"
	"runtime"
	"strings"
)

type Snapshot struct {
	LinksActive           int
	RedirectsL1           uint64
	RedirectsL2           uint64
	RedirectsOrigin       uint64
	CacheHits             uint64
	CacheMisses           uint64
	CacheEvictions        uint64
	CacheEntries          int
	SingleflightCoalesced uint64
	RateLimitAllowed      uint64
	RateLimitRejected     uint64
	AnalyticsProcessed    uint64
	AnalyticsDropped      uint64
	AnalyticsQueueDepth   int
	SSESubscribers        int
	LatencyP50US          int64
	LatencyP95US          int64
	LatencyP99US          int64
	UptimeSeconds         float64
}

func WritePrometheus(w http.ResponseWriter, s Snapshot) {
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)

	var b strings.Builder
	b.WriteString("# HELP bithop_links_active Active non-expired short links.\n")
	b.WriteString("# TYPE bithop_links_active gauge\n")
	fmt.Fprintf(&b, "bithop_links_active %d\n", s.LinksActive)

	b.WriteString("# HELP bithop_redirects_total Total redirects served by cache tier.\n")
	b.WriteString("# TYPE bithop_redirects_total counter\n")
	fmt.Fprintf(&b, "bithop_redirects_total{tier=\"l1\"} %d\n", s.RedirectsL1)
	fmt.Fprintf(&b, "bithop_redirects_total{tier=\"l2\"} %d\n", s.RedirectsL2)
	fmt.Fprintf(&b, "bithop_redirects_total{tier=\"origin\"} %d\n", s.RedirectsOrigin)

	b.WriteString("# HELP bithop_cache_requests_total L1 sharded LRU cache hits and misses.\n")
	b.WriteString("# TYPE bithop_cache_requests_total counter\n")
	fmt.Fprintf(&b, "bithop_cache_requests_total{result=\"hit\"} %d\n", s.CacheHits)
	fmt.Fprintf(&b, "bithop_cache_requests_total{result=\"miss\"} %d\n", s.CacheMisses)

	b.WriteString("# HELP bithop_cache_evictions_total Total L1 cache evictions.\n")
	b.WriteString("# TYPE bithop_cache_evictions_total counter\n")
	fmt.Fprintf(&b, "bithop_cache_evictions_total %d\n", s.CacheEvictions)

	b.WriteString("# HELP bithop_singleflight_coalesced_total Cache-miss requests deduplicated by singleflight.\n")
	b.WriteString("# TYPE bithop_singleflight_coalesced_total counter\n")
	fmt.Fprintf(&b, "bithop_singleflight_coalesced_total %d\n", s.SingleflightCoalesced)

	b.WriteString("# HELP bithop_ratelimit_decisions_total Rate limiter allow and reject counts.\n")
	b.WriteString("# TYPE bithop_ratelimit_decisions_total counter\n")
	fmt.Fprintf(&b, "bithop_ratelimit_decisions_total{result=\"allowed\"} %d\n", s.RateLimitAllowed)
	fmt.Fprintf(&b, "bithop_ratelimit_decisions_total{result=\"rejected\"} %d\n", s.RateLimitRejected)

	b.WriteString("# HELP bithop_redirect_latency_microseconds Recent redirect latency percentiles.\n")
	b.WriteString("# TYPE bithop_redirect_latency_microseconds gauge\n")
	fmt.Fprintf(&b, "bithop_redirect_latency_microseconds{quantile=\"0.50\"} %d\n", s.LatencyP50US)
	fmt.Fprintf(&b, "bithop_redirect_latency_microseconds{quantile=\"0.95\"} %d\n", s.LatencyP95US)
	fmt.Fprintf(&b, "bithop_redirect_latency_microseconds{quantile=\"0.99\"} %d\n", s.LatencyP99US)

	b.WriteString("# HELP bithop_analytics_queue_depth Buffered click events waiting for workers.\n")
	b.WriteString("# TYPE bithop_analytics_queue_depth gauge\n")
	fmt.Fprintf(&b, "bithop_analytics_queue_depth %d\n", s.AnalyticsQueueDepth)

	b.WriteString("# HELP bithop_sse_subscribers Active SSE dashboard streams.\n")
	b.WriteString("# TYPE bithop_sse_subscribers gauge\n")
	fmt.Fprintf(&b, "bithop_sse_subscribers %d\n", s.SSESubscribers)

	b.WriteString("# HELP bithop_uptime_seconds Process uptime in seconds.\n")
	b.WriteString("# TYPE bithop_uptime_seconds gauge\n")
	fmt.Fprintf(&b, "bithop_uptime_seconds %.2f\n", s.UptimeSeconds)

	b.WriteString("# HELP go_goroutines Current number of goroutines.\n")
	b.WriteString("# TYPE go_goroutines gauge\n")
	fmt.Fprintf(&b, "go_goroutines %d\n", runtime.NumGoroutine())

	b.WriteString("# HELP go_memstats_alloc_bytes Bytes of allocated heap objects.\n")
	b.WriteString("# TYPE go_memstats_alloc_bytes gauge\n")
	fmt.Fprintf(&b, "go_memstats_alloc_bytes %d\n", mem.Alloc)

	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(b.String()))
}
