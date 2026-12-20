CREATE TABLE metadata (
    key TEXT PRIMARY KEY,
    value TEXT NOT NULL
) WITHOUT ROWID;

-- Never reuse an ID after deletion. An in-flight result must not be attributed
-- to a newly created target or node.
CREATE TABLE nodes (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL,
    provider TEXT NOT NULL,
    region TEXT NOT NULL,
    config TEXT NOT NULL,
    price REAL NOT NULL CHECK (price >= 0),
    billing_months INTEGER NOT NULL CHECK (billing_months > 0),
    line TEXT NOT NULL,
    expires TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL,
    last_seen INTEGER NOT NULL DEFAULT 0,
    revoked INTEGER NOT NULL DEFAULT 0 CHECK (revoked IN (0, 1)),
    token_hash BLOB UNIQUE,
    key_changed_at INTEGER NOT NULL DEFAULT 0,
    system_json TEXT NOT NULL DEFAULT '{}'
);

CREATE TABLE targets (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('icmp','tcp','dns','http','https','tls','trace','throughput')),
    host TEXT NOT NULL,
    port INTEGER NOT NULL,
    path TEXT NOT NULL,
    family INTEGER NOT NULL CHECK (family IN (4,6)),
    interval_sec INTEGER NOT NULL CHECK (interval_sec BETWEEN 15 AND 86400),
    max_bytes INTEGER NOT NULL DEFAULT 0,
    enabled INTEGER NOT NULL CHECK (enabled IN (0,1)),
    authorized INTEGER NOT NULL CHECK (authorized IN (0,1)),
    created_at INTEGER NOT NULL
);
CREATE TABLE target_nodes (
    target_id INTEGER NOT NULL REFERENCES targets(id) ON DELETE CASCADE,
    node_id INTEGER NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    PRIMARY KEY (target_id, node_id)
) WITHOUT ROWID;
CREATE INDEX node_targets ON target_nodes(node_id, target_id);

CREATE TABLE samples (
    id INTEGER PRIMARY KEY,
    node_id INTEGER NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    target_id INTEGER NOT NULL REFERENCES targets(id) ON DELETE CASCADE,
    at INTEGER NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('ok', 'failed', 'missing')),
    reason TEXT NOT NULL DEFAULT '',
    latency_ms REAL,
    jitter_ms REAL,
    loss_pct REAL CHECK (loss_pct BETWEEN 0 AND 100),
    mbps REAL,
    bytes INTEGER NOT NULL DEFAULT 0,
    hops TEXT NOT NULL DEFAULT '[]',
    UNIQUE (node_id, target_id, at)
);
CREATE INDEX samples_expiry ON samples(at);
CREATE INDEX samples_by_target ON samples(target_id);

CREATE TABLE hourly (
    node_id INTEGER NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    target_id INTEGER NOT NULL REFERENCES targets(id) ON DELETE CASCADE,
    at INTEGER NOT NULL,
    data BLOB NOT NULL,
    PRIMARY KEY (node_id, target_id, at)
) WITHOUT ROWID;
CREATE INDEX hourly_expiry ON hourly(at);
CREATE INDEX hourly_by_target ON hourly(target_id);

CREATE TABLE schedules (
    id INTEGER PRIMARY KEY,
    node_id INTEGER NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    target_id INTEGER NOT NULL REFERENCES targets(id) ON DELETE CASCADE,
    started_at INTEGER NOT NULL,
    ended_at INTEGER NOT NULL DEFAULT 0,
    interval_sec INTEGER NOT NULL
);
CREATE UNIQUE INDEX active_schedule ON schedules(node_id,target_id) WHERE ended_at=0;
CREATE INDEX schedule_windows ON schedules(node_id,target_id,started_at);
CREATE INDEX schedule_by_target ON schedules(target_id);
