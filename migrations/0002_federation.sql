-- 0002_federation.sql
create table if not exists federated_cell_stats (
  origin_instance  text not null,
  h3_r9            bigint not null,
  carrier          text not null,
  rat              text not null,
  window_days      smallint not null default 90,
  n                integer not null,
  contributor_n    integer not null,
  score            real,
  score_p10        real,
  score_p90        real,
  down_mbps        real,
  up_mbps          real,
  latency_ms       real,
  jitter_ms        real,
  loss_pct         real,
  rsrp_dbm         smallint,
  confidence       real not null default 0,
  last_captured_at timestamptz not null,
  updated_at       timestamptz not null default now(),
  primary key (origin_instance, h3_r9, carrier, rat)
);

create index if not exists federated_cell_stats_cell_idx
  on federated_cell_stats (h3_r9, carrier, rat, last_captured_at desc);
