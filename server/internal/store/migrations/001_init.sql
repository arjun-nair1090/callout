CREATE TABLE tests (
    id              text PRIMARY KEY,
    created_at      timestamptz NOT NULL DEFAULT now(),
    conn_type       text NOT NULL CHECK (conn_type IN ('wifi', 'cable', 'mobile')),
    country         text NOT NULL,
    state           text NOT NULL,
    city            text NOT NULL,
    isp             text NOT NULL,
    asn             bigint NOT NULL,
    tester_id       text NOT NULL,
    sent            integer NOT NULL,
    received        integer NOT NULL,
    loss_pct        double precision NOT NULL,
    median_ms       double precision NOT NULL,
    p95_ms          double precision NOT NULL,
    jitter_ms       double precision NOT NULL,
    spikes          integer NOT NULL,
    has_load        boolean NOT NULL,
    load_down_median_ms double precision,
    load_up_median_ms   double precision,
    load_down_loss_pct  double precision,
    load_up_loss_pct    double precision,
    load_bloat_ms       double precision,
    load_down_mbps      double precision,
    load_up_mbps        double precision,
    load_grade          text,
    load_skip       text NOT NULL DEFAULT '' CHECK (load_skip IN ('', 'off', 'busy', 'budget', 'disabled')),
    CONSTRAINT has_load_matches_columns CHECK (
        (has_load AND num_nonnulls(load_down_median_ms, load_up_median_ms, load_down_loss_pct, load_up_loss_pct,
            load_bloat_ms, load_down_mbps, load_up_mbps, load_grade) = 8)
        OR
        (NOT has_load AND num_nonnulls(load_down_median_ms, load_up_median_ms, load_down_loss_pct, load_up_loss_pct,
            load_bloat_ms, load_down_mbps, load_up_mbps, load_grade) = 0)
    )
);

CREATE INDEX tests_created_at_idx ON tests (created_at);
CREATE INDEX tests_state_isp_created_at_idx ON tests (state, isp, created_at);

CREATE TABLE egress_monthly (
    month date PRIMARY KEY,
    bytes bigint NOT NULL
);
