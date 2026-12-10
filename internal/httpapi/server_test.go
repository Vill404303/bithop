package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"bithop/internal/analytics"
	"bithop/internal/cache"
	"bithop/internal/config"
	"bithop/internal/idgen"
	"bithop/internal/ratelimit"
	"bithop/internal/storage"
)

func newTestServer(t *testing.T) (*Server, func()) {
	t.Helper()
	cfg := config.Config{
		NodeID:             1,
		CacheCapacity:      128,
		CacheTTL:           time.Minute,
		AnalyticsWorkers:   2,
		AnalyticsBuffer:    128,
		MaxLinksPerSession: 30,
	}
	gen, err := idgen.NewSnowflake(1)
	if err != nil {
		t.Fatal(err)
	}
	repo, err := storage.NewFileStore("")
	if err != nil {
		t.Fatal(err)
	}
	l1 := cache.NewShardedLRU[cachedTarget](128, time.Minute)
	apiLim := ratelimit.New(50, 50, ratelimit.AlgoTokenBucket)
	labLim := ratelimit.New(4, 1, ratelimit.AlgoTokenBucket)
	pipe := analytics.NewPipeline(repo, 2, 128)
	ctx, cancel := context.WithCancel(context.Background())
	pipe.Start(ctx)

	memFS := fstest.MapFS{
		"index.html": {Data: []byte("<html><body>BitHop</body></html>")},
	}
	srv := NewServer(cfg, gen, repo, l1, nil, false, apiLim, labLim, pipe, memFS)
	return srv, func() {
		cancel()
		pipe.Wait()
	}
}

func sessionCookieFrom(t *testing.T, rec *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, c := range rec.Result().Cookies() {
		if c.Name == sessionCookieName {
			return c
		}
	}
	t.Fatalf("expected %s cookie to be set", sessionCookieName)
	return nil
}

func TestCreateRedirectAndMetricsFlow(t *testing.T) {
	srv, cleanup := newTestServer(t)
	defer cleanup()

	body := bytes.NewBufferString(`{"destination":"https://go.dev/doc/","alias":"godev"}`)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/links", body)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 Created, got %d (%s)", rec.Code, rec.Body.String())
	}
	cookie := sessionCookieFrom(t, rec)
	if !cookie.HttpOnly {
		t.Fatal("expected HttpOnly session cookie")
	}

	redirReq := httptest.NewRequest(http.MethodGet, "/godev", nil)
	redirRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(redirRec, redirReq)

	if redirRec.Code != http.StatusFound {
		t.Fatalf("expected 302 Found, got %d", redirRec.Code)
	}
	if loc := redirRec.Header().Get("Location"); loc != "https://go.dev/doc/" {
		t.Fatalf("unexpected Location header %q", loc)
	}
	if tier := redirRec.Header().Get("X-BitHop-Cache"); tier != "L1" {
		t.Fatalf("expected warm L1 cache hit, got %q", tier)
	}

	metricsReq := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	metricsRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(metricsRec, metricsReq)

	if metricsRec.Code != http.StatusOK || !strings.Contains(metricsRec.Body.String(), "bithop_redirects_total") {
		t.Fatalf("expected Prometheus metrics output, got status=%d", metricsRec.Code)
	}
}

func TestCrossUserSessionIsolation(t *testing.T) {
	srv, cleanup := newTestServer(t)
	defer cleanup()

	// User A creates a private link in their workspace.
	reqA := httptest.NewRequest(http.MethodPost, "/api/v1/links", bytes.NewBufferString(`{"destination":"https://go.dev","alias":"secret-a"}`))
	recA := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recA, reqA)
	if recA.Code != http.StatusCreated {
		t.Fatalf("user A create failed: %d", recA.Code)
	}
	cookieA := sessionCookieFrom(t, recA)

	// User B visits the app and receives a distinct session cookie.
	reqBInit := httptest.NewRequest(http.MethodGet, "/api/v1/links", nil)
	recBInit := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recBInit, reqBInit)
	cookieB := sessionCookieFrom(t, recBInit)
	if cookieA.Value == cookieB.Value {
		t.Fatal("expected distinct session cookies for separate visitors")
	}

	var listB struct {
		Total int `json:"total"`
	}
	if err := json.Unmarshal(recBInit.Body.Bytes(), &listB); err != nil {
		t.Fatal(err)
	}
	if listB.Total != 0 {
		t.Fatalf("user B must not see user A links, got total=%d", listB.Total)
	}

	// User B cannot inspect, ping, or delete user A's link.
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v1/links/secret-a"},
		{http.MethodPost, "/api/v1/links/secret-a/ping"},
		{http.MethodDelete, "/api/v1/links/secret-a"},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		req.AddCookie(cookieB)
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("user B %s %s expected 404, got %d", tc.method, tc.path, rec.Code)
		}
	}

	// User B CAN still follow the public short link redirect.
	redirReq := httptest.NewRequest(http.MethodGet, "/secret-a", nil)
	redirReq.AddCookie(cookieB)
	redirRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(redirRec, redirReq)
	if redirRec.Code != http.StatusFound {
		t.Fatalf("public redirect should succeed for any visitor, got %d", redirRec.Code)
	}

	// Both User A and User B can seed sample links independently without colliding.
	for _, c := range []*http.Cookie{cookieA, cookieB} {
		seedReq := httptest.NewRequest(http.MethodPost, "/api/v1/links/seed", nil)
		seedReq.AddCookie(c)
		seedRec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(seedRec, seedReq)
		if seedRec.Code != http.StatusOK {
			t.Fatalf("seed failed with status %d", seedRec.Code)
		}
		var resp struct {
			Seeded int `json:"seeded"`
		}
		_ = json.Unmarshal(seedRec.Body.Bytes(), &resp)
		if resp.Seeded != 3 {
			t.Fatalf("expected 3 seeded links per workspace, got %d", resp.Seeded)
		}
	}

	// User A can still see their own link + 3 seeded links (4 total).
	listAReq := httptest.NewRequest(http.MethodGet, "/api/v1/links", nil)
	listAReq.AddCookie(cookieA)
	listARec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(listARec, listAReq)
	var listA struct {
		Total int `json:"total"`
	}
	_ = json.Unmarshal(listARec.Body.Bytes(), &listA)
	if listA.Total != 4 {
		t.Fatalf("expected user A to have 4 links, got %d", listA.Total)
	}
}

func TestBurstLabEnforcesRateLimit(t *testing.T) {
	srv, cleanup := newTestServer(t)
	defer cleanup()

	body := bytes.NewBufferString(`{"requests":10}`)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/lab/burst", body)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK from burst lab, got %d", rec.Code)
	}

	var resp struct {
		Allowed int `json:"allowed"`
		Blocked int `json:"blocked"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Allowed != 4 || resp.Blocked != 6 {
		t.Fatalf("expected 4 allowed and 6 blocked for capacity 4, got allowed=%d blocked=%d", resp.Allowed, resp.Blocked)
	}
}

func TestRejectInvalidURLSchemes(t *testing.T) {
	srv, cleanup := newTestServer(t)
	defer cleanup()

	body := bytes.NewBufferString(`{"destination":"javascript:alert(1)"}`)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/links", body)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 Bad Request for javascript scheme, got %d", rec.Code)
	}
}
