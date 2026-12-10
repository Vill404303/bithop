package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"net"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"bithop/internal/analytics"
	"bithop/internal/cache"
	"bithop/internal/config"
	"bithop/internal/idgen"
	"bithop/internal/metrics"
	"bithop/internal/ratelimit"
	"bithop/internal/security"
	"bithop/internal/storage"
)

const (
	maxJSONBodyBytes   = 64 * 1024
	maxSessionLimiters = 512
)

type cachedTarget struct {
	OwnerID     string     `json:"owner_id"`
	Destination string     `json:"destination"`
	ExpiresAt   *time.Time `json:"expires_at,omitempty"`
}

type Server struct {
	cfg        config.Config
	startedAt  time.Time
	idGen      *idgen.Snowflake
	repo       storage.Repository
	l1         *cache.ShardedLRU[cachedTarget]
	l2         *cache.RedisRESPClient
	l2Online   bool
	sf         *cache.Singleflight[cachedTarget]
	apiLimiter *ratelimit.Limiter
	labDefault ratelimit.Policy
	labMu      sync.Mutex
	labByOwner map[string]*ratelimit.Limiter
	pipeline   *analytics.Pipeline
	staticFS   fs.FS
	mux        *http.ServeMux
}

func NewServerDefaultCache(
	cfg config.Config,
	idGen *idgen.Snowflake,
	repo storage.Repository,
	l2 *cache.RedisRESPClient,
	l2Online bool,
	apiLimiter *ratelimit.Limiter,
	labLimiter *ratelimit.Limiter,
	pipeline *analytics.Pipeline,
	staticFS fs.FS,
) *Server {
	l1 := cache.NewShardedLRU[cachedTarget](cfg.CacheCapacity, cfg.CacheTTL)
	return NewServer(cfg, idGen, repo, l1, l2, l2Online, apiLimiter, labLimiter, pipeline, staticFS)
}

func NewServer(
	cfg config.Config,
	idGen *idgen.Snowflake,
	repo storage.Repository,
	l1 *cache.ShardedLRU[cachedTarget],
	l2 *cache.RedisRESPClient,
	l2Online bool,
	apiLimiter *ratelimit.Limiter,
	labLimiter *ratelimit.Limiter,
	pipeline *analytics.Pipeline,
	staticFS fs.FS,
) *Server {
	if cfg.MaxLinksPerSession <= 0 {
		cfg.MaxLinksPerSession = 30
	}
	defaultPolicy := ratelimit.Policy{
		Algorithm: ratelimit.AlgoTokenBucket,
		Capacity:  20,
		RefillRPS: 5,
	}
	if labLimiter != nil {
		defaultPolicy = labLimiter.Policy()
	}

	s := &Server{
		cfg:        cfg,
		startedAt:  time.Now(),
		idGen:      idGen,
		repo:       repo,
		l1:         l1,
		l2:         l2,
		l2Online:   l2Online,
		sf:         cache.NewSingleflight[cachedTarget](),
		apiLimiter: apiLimiter,
		labDefault: defaultPolicy,
		labByOwner: make(map[string]*ratelimit.Limiter),
		pipeline:   pipeline,
		staticFS:   staticFS,
		mux:        http.NewServeMux(),
	}
	s.registerRoutes()
	return s
}

func (s *Server) labLimiterFor(sid string) *ratelimit.Limiter {
	s.labMu.Lock()
	defer s.labMu.Unlock()
	if lim, ok := s.labByOwner[sid]; ok {
		return lim
	}
	if len(s.labByOwner) >= maxSessionLimiters {
		for k := range s.labByOwner {
			delete(s.labByOwner, k)
			break
		}
	}
	lim := ratelimit.New(s.labDefault.Capacity, s.labDefault.RefillRPS, s.labDefault.Algorithm)
	s.labByOwner[sid] = lim
	return lim
}

func (s *Server) labTotals() (allowed uint64, rejected uint64) {
	s.labMu.Lock()
	defer s.labMu.Unlock()
	for _, lim := range s.labByOwner {
		a, r := lim.Totals()
		allowed += a
		rejected += r
	}
	return allowed, rejected
}

func (s *Server) Handler() http.Handler {
	return s.securityHeaders(s.mux)
}

func (s *Server) registerRoutes() {
	s.mux.HandleFunc("GET /healthz", s.handleHealth)
	s.mux.HandleFunc("GET /readyz", s.handleHealth)
	s.mux.HandleFunc("GET /metrics", s.handleMetrics)

	s.mux.HandleFunc("GET /api/v1/links", s.handleListLinks)
	s.mux.HandleFunc("POST /api/v1/links", s.handleCreateLink)
	s.mux.HandleFunc("POST /api/v1/links/seed", s.handleSeedLinks)
	s.mux.HandleFunc("GET /api/v1/links/{code}", s.handleGetLink)
	s.mux.HandleFunc("DELETE /api/v1/links/{code}", s.handleDeleteLink)
	s.mux.HandleFunc("POST /api/v1/links/{code}/ping", s.handlePingLink)

	s.mux.HandleFunc("GET /api/v1/stats", s.handleStats)
	s.mux.HandleFunc("GET /api/v1/ratelimit", s.handleGetRateLimit)
	s.mux.HandleFunc("PUT /api/v1/ratelimit", s.handleUpdateRateLimit)
	s.mux.HandleFunc("POST /api/v1/ratelimit/reset", s.handleResetRateLimit)
	s.mux.HandleFunc("POST /api/v1/lab/burst", s.handleBurstLab)
	s.mux.HandleFunc("GET /api/v1/stream", s.handleStream)

	s.mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServer(http.FS(s.staticFS))))
	s.mux.HandleFunc("GET /{$}", s.handleIndex)
	s.mux.HandleFunc("GET /{code}", s.handleRedirect)
}

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
		if r.URL.Path == "/" {
			w.Header().Set("Content-Security-Policy",
				"default-src 'self'; style-src 'self' https://fonts.googleapis.com 'unsafe-inline'; font-src 'self' https://fonts.gstatic.com; img-src 'self' data:; connect-src 'self'; script-src 'self'")
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	_ = s.ensureSession(w, r)
	if s.cfg.DevStaticDir != "" {
		http.ServeFile(w, r, s.cfg.DevStaticDir+"/index.html")
		return
	}
	raw, err := fs.ReadFile(s.staticFS, "index.html")
	if err != nil {
		http.Error(w, "UI bundle unavailable", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(raw)
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status":         "ok",
		"service":        "bithop",
		"node_id":        s.cfg.NodeID,
		"uptime_seconds": math.Round(time.Since(s.startedAt).Seconds()*100) / 100,
		"redis_l2":       s.l2Online,
		"links_active":   s.repo.Count(),
	})
}

func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	metrics.WritePrometheus(w, s.buildMetricSnapshot())
}

func (s *Server) handleListLinks(w http.ResponseWriter, r *http.Request) {
	sid := s.ensureSession(w, r)
	links := s.repo.ListByOwner(sid, s.cfg.MaxLinksPerSession)
	base := s.resolveBaseURL(r)
	items := make([]map[string]any, 0, len(links))
	for _, l := range links {
		_, cached := s.l1.Get(l.Code)
		items = append(items, serializeLink(l, base, cached))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"links":         items,
		"total":         len(items),
		"limit":         s.cfg.MaxLinksPerSession,
		"workspace_tag": workspaceTag(sid),
	})
}

type createLinkReq struct {
	Destination string `json:"destination"`
	Alias       string `json:"alias"`
	TTLSeconds  int    `json:"ttl_seconds"`
}

func (s *Server) handleCreateLink(w http.ResponseWriter, r *http.Request) {
	sid := s.ensureSession(w, r)
	clientKey := "create:" + s.clientIP(r)
	dec := s.apiLimiter.Allow(clientKey)
	writeRateHeaders(w, dec)
	if !dec.Allowed {
		s.pipeline.Broadcast(analytics.StreamEvent{
			OwnerID: sid,
			Type:    "ratelimit",
			Summary: "POST /api/v1/links blocked (429)",
			Status:  http.StatusTooManyRequests,
			Meta:    map[string]any{"algorithm": dec.Algorithm},
		})
		writeJSON(w, http.StatusTooManyRequests, map[string]any{
			"error":          "rate limit exceeded, retry after backoff",
			"retry_after_ms": dec.RetryAfter.Milliseconds(),
			"algorithm":      dec.Algorithm,
		})
		return
	}

	if s.repo.CountByOwner(sid) >= s.cfg.MaxLinksPerSession {
		writeJSON(w, http.StatusTooManyRequests, map[string]any{
			"error": fmt.Sprintf("workspace limit reached (%d links max); delete a link to add more", s.cfg.MaxLinksPerSession),
		})
		return
	}

	var req createLinkReq
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}

	dest, err := security.ValidateDestinationURL(req.Destination, s.cfg.BlockPrivateIPs)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}

	alias, err := security.ValidateAlias(req.Alias)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}

	code, id, err := s.idGen.NextCode()
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "ID generator temporarily unavailable"})
		return
	}
	custom := false
	if alias != "" {
		code = alias
		custom = true
	}

	now := time.Now().UTC()
	var expiresAt *time.Time
	if req.TTLSeconds > 0 {
		if req.TTLSeconds > 30*24*3600 {
			req.TTLSeconds = 30 * 24 * 3600
		}
		exp := now.Add(time.Duration(req.TTLSeconds) * time.Second)
		expiresAt = &exp
	}

	link := &storage.Link{
		ID:          id,
		OwnerID:     sid,
		Code:        code,
		Destination: dest,
		CustomAlias: custom,
		CreatedAt:   now,
		ExpiresAt:   expiresAt,
		Referrers:   make(map[string]int),
		Devices:     make(map[string]int),
		RecentHits:  make([]storage.ClickRecord, 0),
	}

	if err := s.repo.Create(link); err != nil {
		if errors.Is(err, storage.ErrAlreadyExists) {
			writeJSON(w, http.StatusConflict, map[string]any{"error": "alias is already in use"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to persist link"})
		return
	}

	s.warmCache(link.Code, cachedTarget{OwnerID: sid, Destination: link.Destination, ExpiresAt: link.ExpiresAt})
	s.pipeline.Broadcast(analytics.StreamEvent{
		OwnerID: sid,
		Type:    "create",
		Summary: "created /" + link.Code,
		Code:    link.Code,
		Status:  http.StatusCreated,
		Meta:    map[string]any{"custom_alias": custom, "node_id": s.cfg.NodeID},
	})

	writeJSON(w, http.StatusCreated, map[string]any{
		"link": serializeLink(link, s.resolveBaseURL(r), true),
	})
}

func (s *Server) handleSeedLinks(w http.ResponseWriter, r *http.Request) {
	sid := s.ensureSession(w, r)
	suffix := workspaceSeedSuffix(sid)
	samples := []struct {
		alias string
		dest  string
	}{
		{alias: "go-" + suffix, dest: "https://go.dev/doc/"},
		{alias: "pg-" + suffix, dest: "https://www.postgresql.org/docs/current/indexes.html"},
		{alias: "rd-" + suffix, dest: "https://redis.io/docs/latest/develop/programmability/eval-intro/"},
	}

	created := 0
	for _, item := range samples {
		if s.repo.CountByOwner(sid) >= s.cfg.MaxLinksPerSession {
			break
		}
		_, id, err := s.idGen.NextCode()
		if err != nil {
			continue
		}
		link := &storage.Link{
			ID:          id,
			OwnerID:     sid,
			Code:        item.alias,
			Destination: item.dest,
			CustomAlias: true,
			CreatedAt:   time.Now().UTC(),
			Referrers:   make(map[string]int),
			Devices:     make(map[string]int),
			RecentHits:  make([]storage.ClickRecord, 0),
		}
		if err := s.repo.Create(link); err == nil {
			s.warmCache(link.Code, cachedTarget{OwnerID: sid, Destination: link.Destination})
			created++
		}
	}

	s.pipeline.Broadcast(analytics.StreamEvent{
		OwnerID: sid,
		Type:    "create",
		Summary: fmt.Sprintf("seeded %d sample links", created),
		Status:  http.StatusOK,
	})

	writeJSON(w, http.StatusOK, map[string]any{
		"seeded": created,
		"total":  s.repo.CountByOwner(sid),
	})
}

func (s *Server) handleGetLink(w http.ResponseWriter, r *http.Request) {
	sid := s.ensureSession(w, r)
	code := r.PathValue("code")
	link, err := s.repo.GetByCode(code)
	if err != nil {
		status := http.StatusNotFound
		if errors.Is(err, storage.ErrExpired) {
			status = http.StatusGone
		}
		writeJSON(w, status, map[string]any{"error": err.Error()})
		return
	}
	// Return 404 rather than 403 so non-owners cannot probe whether another user owns a code.
	if link.OwnerID != sid {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": storage.ErrNotFound.Error()})
		return
	}
	_, cached := s.l1.Get(code)
	writeJSON(w, http.StatusOK, map[string]any{
		"link": serializeLink(link, s.resolveBaseURL(r), cached),
	})
}

func (s *Server) handleDeleteLink(w http.ResponseWriter, r *http.Request) {
	sid := s.ensureSession(w, r)
	code := r.PathValue("code")
	if err := s.repo.DeleteByOwner(code, sid); err != nil {
		if errors.Is(err, storage.ErrNotFound) || errors.Is(err, storage.ErrForbidden) {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "link not found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "delete failed"})
		return
	}
	s.l1.Delete(code)
	if s.l2 != nil && s.l2Online {
		_ = s.l2.Del("bithop:code:" + code)
	}
	s.pipeline.Broadcast(analytics.StreamEvent{
		OwnerID: sid,
		Type:    "delete",
		Summary: "deleted /" + code + " & evicted cache",
		Code:    code,
		Status:  http.StatusOK,
	})
	writeJSON(w, http.StatusOK, map[string]any{"deleted": code})
}

type pingReq struct {
	EvictCache bool `json:"evict_cache"`
}

// handlePingLink runs the real lookup and async analytics pipeline without leaving the workbench UI.
func (s *Server) handlePingLink(w http.ResponseWriter, r *http.Request) {
	sid := s.ensureSession(w, r)
	code := r.PathValue("code")

	link, err := s.repo.GetByCode(code)
	if err != nil || link.OwnerID != sid {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": storage.ErrNotFound.Error()})
		return
	}

	var req pingReq
	_ = decodeJSON(r, &req)
	if req.EvictCache {
		s.l1.Delete(code)
	}

	start := time.Now()
	target, tier, coalesced, err := s.resolveTarget(code)
	elapsedUS := time.Since(start).Microseconds()
	if err != nil {
		status := http.StatusNotFound
		if errors.Is(err, storage.ErrExpired) {
			status = http.StatusGone
		}
		writeJSON(w, status, map[string]any{"error": err.Error()})
		return
	}

	s.pipeline.EnqueueClick(analytics.ClickEvent{
		OwnerID:     target.OwnerID,
		Code:        code,
		Destination: target.Destination,
		Referrer:    "workbench-ping",
		UserAgent:   r.UserAgent(),
		CacheTier:   tier,
		LatencyUS:   elapsedUS,
		Timestamp:   time.Now().UTC(),
	})

	writeJSON(w, http.StatusOK, map[string]any{
		"code":        code,
		"destination": target.Destination,
		"cache_tier":  tier,
		"coalesced":   coalesced,
		"latency_us":  elapsedUS,
	})
}

func (s *Server) handleRedirect(w http.ResponseWriter, r *http.Request) {
	code := strings.TrimSpace(r.PathValue("code"))
	if code == "" || strings.Contains(code, "/") {
		http.NotFound(w, r)
		return
	}

	start := time.Now()
	target, tier, coalesced, err := s.resolveTarget(code)
	elapsedUS := time.Since(start).Microseconds()
	if err != nil {
		if errors.Is(err, storage.ErrExpired) {
			http.Error(w, "410 Gone: this BitHop short link has expired", http.StatusGone)
			return
		}
		http.NotFound(w, r)
		return
	}

	s.pipeline.EnqueueClick(analytics.ClickEvent{
		OwnerID:     target.OwnerID,
		Code:        code,
		Destination: target.Destination,
		Referrer:    r.Referer(),
		UserAgent:   r.UserAgent(),
		CacheTier:   tier,
		LatencyUS:   elapsedUS,
		Timestamp:   time.Now().UTC(),
	})

	w.Header().Set("X-BitHop-Cache", tier)
	w.Header().Set("X-BitHop-Latency-Us", strconv.FormatInt(elapsedUS, 10))
	w.Header().Set("X-BitHop-Node", strconv.FormatInt(s.cfg.NodeID, 10))
	if coalesced {
		w.Header().Set("X-BitHop-Singleflight", "coalesced")
	}
	// Prevent browser-side 302 caching so every demo click reaches BitHop telemetry.
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, target.Destination, http.StatusFound)
}

func (s *Server) resolveTarget(code string) (cachedTarget, string, bool, error) {
	if target, ok := s.l1.Get(code); ok {
		if target.ExpiresAt != nil && time.Now().After(*target.ExpiresAt) {
			s.l1.Delete(code)
			return cachedTarget{}, "L1", false, storage.ErrExpired
		}
		return target, "L1", false, nil
	}

	tier := "ORIGIN"
	target, err, coalesced := s.sf.Do(code, func() (cachedTarget, error) {
		if s.l2 != nil && s.l2Online {
			if raw, rErr := s.l2.Get("bithop:code:" + code); rErr == nil && raw != "" {
				var ct cachedTarget
				if json.Unmarshal([]byte(raw), &ct) == nil && ct.Destination != "" {
					if ct.ExpiresAt != nil && time.Now().After(*ct.ExpiresAt) {
						return cachedTarget{}, storage.ErrExpired
					}
					tier = "L2"
					s.l1.Set(code, ct, s.ttlFor(ct.ExpiresAt))
					return ct, nil
				}
			}
		}

		link, dbErr := s.repo.GetByCode(code)
		if dbErr != nil {
			return cachedTarget{}, dbErr
		}
		ct := cachedTarget{OwnerID: link.OwnerID, Destination: link.Destination, ExpiresAt: link.ExpiresAt}
		s.warmCache(code, ct)
		return ct, nil
	})
	return target, tier, coalesced, err
}

func (s *Server) warmCache(code string, target cachedTarget) {
	ttl := s.ttlFor(target.ExpiresAt)
	s.l1.Set(code, target, ttl)
	if s.l2 != nil && s.l2Online {
		if b, err := json.Marshal(target); err == nil {
			_ = s.l2.SetEX("bithop:code:"+code, string(b), ttl)
		}
	}
}

func (s *Server) ttlFor(exp *time.Time) time.Duration {
	ttl := s.cfg.CacheTTL
	if exp != nil {
		rem := time.Until(*exp)
		if rem > 0 && rem < ttl {
			return rem
		}
	}
	return ttl
}

func (s *Server) handleGetRateLimit(w http.ResponseWriter, r *http.Request) {
	sid := s.ensureSession(w, r)
	lim := s.labLimiterFor(sid)
	writeJSON(w, http.StatusOK, map[string]any{
		"policy": lim.Policy(),
		"bucket": lim.Peek(sid),
	})
}

func (s *Server) handleUpdateRateLimit(w http.ResponseWriter, r *http.Request) {
	sid := s.ensureSession(w, r)
	var p ratelimit.Policy
	if err := decodeJSON(r, &p); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	lim := s.labLimiterFor(sid)
	updated := lim.UpdatePolicy(p)
	s.pipeline.Broadcast(analytics.StreamEvent{
		OwnerID: sid,
		Type:    "config",
		Summary: fmt.Sprintf("limiter set to %s (cap %d, %.1f req/s)", updated.Algorithm, updated.Capacity, updated.RefillRPS),
		Status:  http.StatusOK,
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"policy": updated,
		"bucket": lim.Peek(sid),
	})
}

func (s *Server) handleResetRateLimit(w http.ResponseWriter, r *http.Request) {
	sid := s.ensureSession(w, r)
	lim := s.labLimiterFor(sid)
	lim.Reset(sid)
	writeJSON(w, http.StatusOK, map[string]any{
		"policy": lim.Policy(),
		"bucket": lim.Peek(sid),
	})
}

type burstReq struct {
	Requests int `json:"requests"`
}

type burstTile struct {
	Seq          int   `json:"seq"`
	Status       int   `json:"status"`
	Remaining    int   `json:"remaining"`
	RetryAfterMS int64 `json:"retry_after_ms"`
	LatencyUS    int64 `json:"latency_us"`
}

// handleBurstLab launches concurrent goroutines against the caller's isolated rate limiter
// so visitors can inspect real 200 vs 429 decisions without impacting other sessions.
func (s *Server) handleBurstLab(w http.ResponseWriter, r *http.Request) {
	sid := s.ensureSession(w, r)
	var req burstReq
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if req.Requests < 1 {
		req.Requests = 12
	}
	if req.Requests > 60 {
		req.Requests = 60
	}

	lim := s.labLimiterFor(sid)
	tiles := make([]burstTile, req.Requests)
	var wg sync.WaitGroup
	var lastDec ratelimit.Decision
	var lastMu sync.Mutex

	for i := 0; i < req.Requests; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			t0 := time.Now()
			dec := lim.Allow(sid)
			us := time.Since(t0).Microseconds()
			status := http.StatusOK
			if !dec.Allowed {
				status = http.StatusTooManyRequests
			}
			tiles[idx] = burstTile{
				Seq:          idx + 1,
				Status:       status,
				Remaining:    dec.Remaining,
				RetryAfterMS: dec.RetryAfter.Milliseconds(),
				LatencyUS:    us,
			}
			lastMu.Lock()
			lastDec = dec
			lastMu.Unlock()
		}(i)
	}
	wg.Wait()

	allowed := 0
	blocked := 0
	for _, t := range tiles {
		if t.Status == http.StatusOK {
			allowed++
		} else {
			blocked++
		}
	}

	policy := lim.Policy()
	s.pipeline.Broadcast(analytics.StreamEvent{
		OwnerID: sid,
		Type:    "burst",
		Summary: fmt.Sprintf("burst %d req (%s): %d ok, %d blocked (429)", req.Requests, policy.Algorithm, allowed, blocked),
		Status:  http.StatusOK,
		Meta: map[string]any{
			"allowed":   allowed,
			"blocked":   blocked,
			"algorithm": policy.Algorithm,
		},
	})

	writeRateHeaders(w, lastDec)
	writeJSON(w, http.StatusOK, map[string]any{
		"policy":  policy,
		"allowed": allowed,
		"blocked": blocked,
		"headers": map[string]string{
			"X-RateLimit-Limit":     strconv.Itoa(lastDec.Limit),
			"X-RateLimit-Remaining": strconv.Itoa(lastDec.Remaining),
			"X-RateLimit-Reset":     strconv.FormatInt(lastDec.ResetAt.Unix(), 10),
			"Retry-After":           fmt.Sprintf("%.2fs", lastDec.RetryAfter.Seconds()),
		},
		"tiles": tiles,
	})
}

func (s *Server) handleStats(w http.ResponseWriter, r *http.Request) {
	sid := s.ensureSession(w, r)
	writeJSON(w, http.StatusOK, s.buildStatsPayload(sid))
}

func (s *Server) handleStream(w http.ResponseWriter, r *http.Request) {
	sid := s.ensureSession(w, r)
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	ch, unsub := s.pipeline.Subscribe(sid)
	defer unsub()

	sendSSE := func(eventName string, data []byte) {
		_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", eventName, data)
		flusher.Flush()
	}

	if snap, err := json.Marshal(s.buildStatsPayload(sid)); err == nil {
		sendSSE("snapshot", snap)
	}

	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()

	ctx := r.Context()
	for {
		select {
		case <-ctx.Done():
			return
		case msg := <-ch:
			sendSSE("activity", msg)
		case <-ticker.C:
			if snap, err := json.Marshal(s.buildStatsPayload(sid)); err == nil {
				sendSSE("snapshot", snap)
			}
		}
	}
}

func (s *Server) buildStatsPayload(sid string) map[string]any {
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)

	cStats := s.l1.Stats()
	processed, dropped, l1Hits, l2Hits, orgHits := s.pipeline.Totals()
	lim := s.labLimiterFor(sid)
	labAllow, labReject := lim.Totals()
	lat := s.pipeline.Latency()

	myLinks := s.repo.ListByOwner(sid, s.cfg.MaxLinksPerSession)
	var myRedirects int64
	for _, l := range myLinks {
		myRedirects += l.Clicks
	}

	return map[string]any{
		"node_id":         s.cfg.NodeID,
		"workspace_tag":   workspaceTag(sid),
		"links_limit":     s.cfg.MaxLinksPerSession,
		"uptime_seconds":  math.Round(time.Since(s.startedAt).Seconds()),
		"redis_l2":        s.l2Online,
		"links_active":    len(myLinks),
		"redirects_total": myRedirects,
		"redirects_by_tier": map[string]uint64{
			"l1":     l1Hits,
			"l2":     l2Hits,
			"origin": orgHits,
		},
		"cache":                  cStats,
		"singleflight_coalesced": s.sf.CoalescedTotal(),
		"ratelimit": map[string]any{
			"policy":   lim.Policy(),
			"bucket":   lim.Peek(sid),
			"allowed":  labAllow,
			"rejected": labReject,
		},
		"analytics": map[string]any{
			"processed":       processed,
			"dropped":         dropped,
			"queue_depth":     s.pipeline.QueueDepth(),
			"sse_subscribers": s.pipeline.OwnerSubscriberCount(sid),
		},
		"latency": lat,
		"runtime": map[string]any{
			"go_version":    runtime.Version(),
			"goroutines":    runtime.NumGoroutine(),
			"heap_alloc_kb": mem.Alloc / 1024,
		},
		"recent_events": s.pipeline.RecentEvents(sid),
	}
}

func (s *Server) buildMetricSnapshot() metrics.Snapshot {
	cStats := s.l1.Stats()
	processed, dropped, l1Hits, l2Hits, orgHits := s.pipeline.Totals()
	apiAllow, apiReject := s.apiLimiter.Totals()
	labAllow, labReject := s.labTotals()
	lat := s.pipeline.Latency()
	return metrics.Snapshot{
		LinksActive:           s.repo.Count(),
		RedirectsL1:           l1Hits,
		RedirectsL2:           l2Hits,
		RedirectsOrigin:       orgHits,
		CacheHits:             cStats.Hits,
		CacheMisses:           cStats.Misses,
		CacheEvictions:        cStats.Evictions,
		CacheEntries:          cStats.Size,
		SingleflightCoalesced: s.sf.CoalescedTotal(),
		RateLimitAllowed:      apiAllow + labAllow,
		RateLimitRejected:     apiReject + labReject,
		AnalyticsProcessed:    processed,
		AnalyticsDropped:      dropped,
		AnalyticsQueueDepth:   s.pipeline.QueueDepth(),
		SSESubscribers:        s.pipeline.SubscriberCount(),
		LatencyP50US:          lat.P50US,
		LatencyP95US:          lat.P95US,
		LatencyP99US:          lat.P99US,
		UptimeSeconds:         time.Since(s.startedAt).Seconds(),
	}
}

func (s *Server) resolveBaseURL(r *http.Request) string {
	if s.cfg.BaseURL != "" {
		return s.cfg.BaseURL
	}
	scheme := "http"
	if r.TLS != nil || (s.cfg.TrustProxy && strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")) {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

func (s *Server) clientIP(r *http.Request) string {
	if s.cfg.TrustProxy {
		if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
			if first, _, ok := strings.Cut(xff, ","); ok {
				return strings.TrimSpace(first)
			}
			return xff
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func serializeLink(l *storage.Link, baseURL string, cached bool) map[string]any {
	return map[string]any{
		"id":            l.ID,
		"code":          l.Code,
		"short_url":     baseURL + "/" + l.Code,
		"destination":   l.Destination,
		"custom_alias":  l.CustomAlias,
		"created_at":    l.CreatedAt,
		"expires_at":    l.ExpiresAt,
		"clicks":        l.Clicks,
		"last_click_at": l.LastClickAt,
		"referrers":     l.Referrers,
		"devices":       l.Devices,
		"recent_hits":   l.RecentHits,
		"cached_l1":     cached,
	}
}

func writeRateHeaders(w http.ResponseWriter, dec ratelimit.Decision) {
	w.Header().Set("X-RateLimit-Limit", strconv.Itoa(dec.Limit))
	w.Header().Set("X-RateLimit-Remaining", strconv.Itoa(dec.Remaining))
	w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(dec.ResetAt.Unix(), 10))
	if !dec.Allowed && dec.RetryAfter > 0 {
		secs := int(math.Ceil(dec.RetryAfter.Seconds()))
		if secs < 1 {
			secs = 1
		}
		w.Header().Set("Retry-After", strconv.Itoa(secs))
	}
}

func decodeJSON(r *http.Request, dst any) error {
	if r.Body == nil {
		return nil
	}
	limited := io.LimitReader(r.Body, maxJSONBodyBytes)
	dec := json.NewDecoder(limited)
	if err := dec.Decode(dst); err != nil {
		if errors.Is(err, io.EOF) {
			return nil
		}
		return errors.New("invalid JSON request body")
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func ListenAndServeGraceful(ctx context.Context, addr string, handler http.Handler) error {
	srv := &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
		return nil
	}
}

func StaticFSOrDisk(embedded fs.FS, devDir string) fs.FS {
	if devDir != "" {
		return os.DirFS(devDir)
	}
	return embedded
}
