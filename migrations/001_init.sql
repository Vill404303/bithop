-- BitHop PostgreSQL Schema (Production Migration 001)
-- Follows PostgreSQL best practices: bigint IDs, text over varchar, timestamptz,
-- targeted B-tree/partial/BRIN indexes for redirect hot paths and time-series clicks.

begin;

create table if not exists links (
    id bigint primary key,
    owner_id text not null default '',
    code text not null,
    destination text not null,
    custom_alias boolean not null default false,
    clicks bigint not null default 0,
    created_at timestamptz not null default now(),
    expires_at timestamptz,
    last_click_at timestamptz,
    constraint links_code_len check (char_length(code) between 3 and 32),
    constraint links_dest_scheme check (destination ~ '^https?://'),
    constraint links_clicks_nonneg check (clicks >= 0)
);

-- Hot redirect lookup index; unique code enforces alias collision safety at DB level.
create unique index if not exists links_code_uidx on links (code);

-- Composite index for per-session private workspace listing ordered by recency.
create index if not exists links_owner_created_idx
    on links (owner_id, created_at desc);

-- Partial index for active links ordered by recency (list endpoint).
create index if not exists links_created_active_idx
    on links (created_at desc)
    where expires_at is null;

-- Partial index for TTL cleanup jobs scanning only expiring links.
create index if not exists links_expires_at_idx
    on links (expires_at)
    where expires_at is not null;

create table if not exists click_events (
    id bigint generated always as identity primary key,
    link_id bigint not null references links (id) on delete cascade,
    clicked_at timestamptz not null default now(),
    referrer text not null default 'direct',
    device text not null default 'desktop',
    cache_tier text not null,
    latency_us integer not null,
    constraint click_events_tier_chk check (cache_tier in ('L1', 'L2', 'ORIGIN')),
    constraint click_events_latency_nonneg check (latency_us >= 0)
);

-- Composite index covers per-link analytics queries sorted by latest hits.
create index if not exists click_events_link_time_idx
    on click_events (link_id, clicked_at desc);

-- BRIN index keeps append-only time-range scans compact as click volume grows.
create index if not exists click_events_clicked_at_brin_idx
    on click_events using brin (clicked_at);

commit;
