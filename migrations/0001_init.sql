-- 0001_init.sql
create extension if not exists pgcrypto;

create table if not exists contributors (
  contributor_id      text primary key,
  public_key          bytea not null,
  key_algo            text not null default 'ES256',
  carrier_mccmnc      text not null,
  sim_slot            smallint not null default 0,
  device_manufacturer text,
  device_model        text,
  app_version         text,
  created_at          timestamptz not null default now(),
  last_seen_at        timestamptz not null default now(),
  disabled_at         timestamptz
);

create table if not exists observations (
  obs_id           uuid not null,
  contributor_id   text not null references contributors(contributor_id),
  captured_at      timestamptz not null,
  h3_r9            bigint not null,
  accuracy_m       real,
  home_mccmnc      text not null,
  serving_plmn     text,
  carrier          text not null,
  rat              text not null check (rat in ('LTE','NR_NSA','NR_SA','UNKNOWN')),
  band             text,
  rsrp_dbm         smallint,
  rsrq_db          real,
  sinr_db          real,
  signal_level     smallint,
  score            real,
  score_version    text not null,
  data_used_bytes  bigint,
  flags            jsonb not null default '{}'::jsonb,
  probes           jsonb not null,
  received_at      timestamptz not null default now(),
  primary key (obs_id, captured_at)
) partition by range (captured_at);

create index if not exists observations_cell_idx
  on observations (h3_r9, carrier, rat, captured_at desc);
create index if not exists observations_contributor_idx
  on observations (contributor_id, captured_at desc);

create table if not exists observations_default
  partition of observations default;

create table if not exists cell_contributions (
  contributor_id text not null,
  h3_r9          bigint not null,
  carrier        text not null,
  rat            text not null check (rat in ('LTE','NR_NSA','NR_SA')),
  obs_id         uuid not null,
  captured_at    timestamptz not null,
  score          real not null,
  score_version  text not null,
  down_mbps      real,
  up_mbps        real,
  latency_ms     real,
  jitter_ms      real,
  loss_pct       real,
  rsrp_dbm       smallint,
  confidence     real not null default 1.0,
  updated_at     timestamptz not null default now(),
  primary key (contributor_id, h3_r9, carrier, rat)
);

create index if not exists cell_contributions_cell_idx
  on cell_contributions (h3_r9, carrier, rat, captured_at desc);

create table if not exists cell_stats (
  snapshot_id     text not null,
  h3_r9           bigint not null,
  carrier         text not null,
  rat             text not null,
  window_days     smallint not null,
  score_version   text not null,
  n               integer not null,
  contributor_n   integer not null,
  score_p50       real,
  score_p10       real,
  score_p90       real,
  down_p50        real,
  up_p50          real,
  latency_p50     real,
  loss_p50        real,
  confidence      real not null,
  computed_at     timestamptz not null,
  primary key (snapshot_id, h3_r9, carrier, rat, window_days)
);

create table if not exists map_snapshots (
  snapshot_id    text primary key,
  created_at     timestamptz not null,
  score_version  text not null,
  layers         jsonb not null,
  status         text not null
);

create table if not exists federation_peers (
  instance_id    text primary key,
  base_url       text not null,
  public_key     bytea not null,
  namespace_id   text,
  remote_seq     bigint not null default 0,
  last_synced_at timestamptz,
  enabled        boolean not null default true
);

create table if not exists federated_contributions (
  origin_instance text not null,
  namespace_id    text not null,
  token           bytea not null,
  h3_r9           bigint not null,
  carrier         text not null,
  rat             text not null,
  captured_at     timestamptz not null,
  score           real,
  metrics         jsonb not null,
  tombstone       boolean not null default false,
  origin_seq      bigint not null,
  primary key (origin_instance, token)
);

create index if not exists federated_cell_idx
  on federated_contributions (h3_r9, carrier, rat);
