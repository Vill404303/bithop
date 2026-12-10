# BitHop

BitHop is a distributed-ready URL shortener, real-time analytics pipeline, and interactive rate-limiter workbench written in Go with a zero-dependency standard library core and an embedded retro pixel web UI.

## What It Demonstrates

1. **Zero-coordination ID generation (`internal/idgen`)**: 64-bit Snowflake IDs (41-bit millisecond timestamp, 10-bit worker node ID, 12-bit per-ms sequence) passed through a bijective SplitMix64 mix and encoded to compact Base62 codes so sequential links are not trivially enumerable.
2. **Multi-tier caching with stampede protection (`internal/cache`)**: 16-shard lock-striped in-memory LRU + TTL cache (L1), an in-house `Singleflight` group that coalesces concurrent misses for a cold hot key into one origin read, and an optional zero-dependency RESP2 Redis client (L2) enabled automatically via `REDIS_ADDR`.
3. **Dual-algorithm rate limiting (`internal/ratelimit`)**: live-switchable **Token Bucket** and **Sliding Window Counter** returning RFC-style `X-RateLimit-Limit`, `X-RateLimit-Remaining`, `X-RateLimit-Reset`, and `Retry-After` headers, plus an atomic Redis Lua script ready for multi-node deployments.
4. **Non-blocking analytics pipeline & SSE broker (`internal/analytics`)**: the `GET /{code}` redirect hot path responds immediately and enqueues click telemetry into a bounded buffered channel (`4096`) consumed by a Go worker pool, streaming live events and sliding-window p50/p95/p99 latencies over Server-Sent Events (`/api/v1/stream`) with graceful shutdown draining.
5. **Per-visitor session isolation**: every browser automatically receives a random 128-bit `HttpOnly` session cookie (`bithop_sid`) with zero login friction. Stored links, link analytics, deletion, SSE event feeds, and Burst Lab buckets are isolated per session while shared `GET /{code}` redirects stay public.
6. **Observability and production assets**: Prometheus text metrics at `/metrics`, JSON health probes at `/healthz` and `/readyz`, PostgreSQL schema migration (`migrations/001_init.sql`) with targeted B-tree/partial/BRIN indexes, multi-stage `Dockerfile`, and `docker-compose.yml` (BitHop + Redis 7 + PostgreSQL 16 + Prometheus).

## Quick Start

Run locally with zero external dependencies (uses embedded UI and atomic JSON file storage at `data/bithop.json`):

```bash
go run ./cmd/bithop
```

Open `http://localhost:8080` in your browser.

Build a single self-contained binary:

```bash
go build -trimpath -ldflags="-s -w" -o bithop ./cmd/bithop
```

Run the full stack with Redis, PostgreSQL, and Prometheus:

```bash
docker compose up --build
```

## Measured Local Benchmarks

Measured on `windows/amd64`, `12th Gen Intel(R) Core(TM) i5-12450H`, Go `1.27.5` (`go test -run=^$ -bench=. -benchmem ./internal/...`):

| Benchmark | Result | Memory | Allocations |
| --- | --- | --- | --- |
| `BenchmarkSnowflakeNextCode` | `343.6 ns/op` | `23 B/op` | `2 allocs/op` |
| `BenchmarkShardedLRUGetHit` (parallel) | `283.1 ns/op` | `0 B/op` | `0 allocs/op` |
| `BenchmarkTokenBucketAllow` | `206.9 ns/op` | `0 B/op` | `0 allocs/op` |

Compiled Windows static binary size (including embedded pixel workbench assets): `7.53 MB`.

End-to-end local HTTP redirect load test (`go run ./scripts/loadtest.go -url http://127.0.0.1:8080/go-doc -n 2000 -c 32`):

- **Throughput:** `8,592.0 req/s` (`2,000 / 2,000` HTTP 302 OK, `0` errors, `233 ms` total)
- **Latency:** `p50 = 2.30 ms` (`2,295 us`), `p95 = 10.14 ms` (`10,136 us`), `p99 = 21.66 ms` (`21,662 us`)

Run the load test yourself against a live server:

```bash
go run ./scripts/loadtest.go -url http://127.0.0.1:8080/go-doc -n 2000 -c 32
```

## Configuration

| Environment Variable | Default | Description |
| --- | --- | --- |
| `PORT` | `8080` | HTTP listen port |
| `NODE_ID` | `1` | Snowflake worker node ID (`0` to `1023`) |
| `BASE_URL` | auto | Public base URL used in shortened links |
| `DATA_FILE` | `data/bithop.json` | Atomic local JSON persistence path |
| `REDIS_ADDR` | empty | Optional Redis `host:port` for L2 distributed cache |
| `REDIS_PASSWORD` | empty | Optional Redis AUTH password |
| `CACHE_CAPACITY` | `4096` | L1 sharded LRU entry capacity |
| `CACHE_TTL_SECONDS` | `300` | Default L1/L2 cache TTL |
| `RATE_LIMIT_CAPACITY` | `20` | Default Burst Lab bucket capacity |
| `RATE_LIMIT_RPS` | `5` | Default Burst Lab refill rate per second |
| `MAX_LINKS_PER_SESSION` | `30` | Maximum active links per anonymous browser session |
| `BLOCK_PRIVATE_IPS` | `false` | Set `true` in public deployments to reject loopback/private redirect targets |
| `TRUST_PROXY` | `false` | Set `true` behind a trusted reverse proxy to read `X-Forwarded-For` |

## API Endpoints

- `POST /api/v1/links` : create short link (`destination`, optional `alias`, optional `ttl_seconds`)
- `GET /api/v1/links` : list active links and L1 cache warmth
- `POST /api/v1/links/seed` : create 3 sample documentation links
- `GET /api/v1/links/{code}` : inspect per-link click count, referrers, devices, and recent latencies
- `POST /api/v1/links/{code}/ping` : execute a live lookup and analytics tick (supports `{"evict_cache": true}` to test cold origin reads)
- `DELETE /api/v1/links/{code}` : delete link and evict cache
- `GET /{code}` : HTTP `302 Found` redirect with `X-BitHop-Cache` and `X-BitHop-Latency-Us` headers
- `GET /api/v1/ratelimit` / `PUT /api/v1/ratelimit` / `POST /api/v1/ratelimit/reset` : inspect, update, or reset rate-limit policy
- `POST /api/v1/lab/burst` : execute `1..60` concurrent goroutines against the live rate limiter
- `GET /api/v1/stream` : Server-Sent Events live telemetry stream
- `GET /metrics` : Prometheus metrics exposition
- `GET /healthz` : service liveness probe

## Project Structure

```text
cmd/bithop/           Entrypoint, wiring, signal-driven graceful shutdown
internal/idgen/       64-bit Snowflake ID generator and Base62 encoder
internal/cache/       16-shard LRU cache, Singleflight group, pure-Go RESP2 Redis client
internal/ratelimit/   Token Bucket, Sliding Window Counter, Redis Lua script
internal/storage/     Repository interface and atomic temp-rename JSON store
internal/analytics/   Bounded buffered channel worker pool, latency percentiles, SSE broker
internal/metrics/     Zero-dependency Prometheus text exporter
internal/security/    Strict URL scheme/host and alias validation
internal/httpapi/     Go 1.22+ ServeMux API, redirect hot path, Burst Lab, security headers
web/                  Embedded retro pixel workbench UI (HTML, CSS, JS)
migrations/           Production PostgreSQL schema and indexes
scripts/              Concurrent Go HTTP load tester
```
