-- This migration runs after nodes, targets and samples have been created.
CREATE TABLE alert_rules (
    kind TEXT PRIMARY KEY,
    enabled INTEGER NOT NULL CHECK(enabled IN (0,1)),
    threshold REAL NOT NULL,
    cooldown_sec INTEGER NOT NULL CHECK(cooldown_sec BETWEEN 0 AND 604800)
);
INSERT INTO alert_rules(kind,enabled,threshold,cooldown_sec) VALUES
    ('latency',1,200,1800),
    ('loss',1,5,1800),
    ('offline',1,60,1800),
    ('cpu',1,90,1800),
    ('memory',1,90,1800),
    ('disk',1,90,1800),
    ('expiry',1,7,86400);

CREATE TABLE events (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    node_id INTEGER NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    target_id INTEGER NOT NULL DEFAULT 0,
    kind TEXT NOT NULL,
    message TEXT NOT NULL,
    started_at INTEGER NOT NULL,
    resolved_at INTEGER NOT NULL DEFAULT 0,
    notified_at INTEGER NOT NULL DEFAULT 0,
    notified_channels INTEGER NOT NULL DEFAULT 0
);
-- Only one active incident per service, node and rule.
CREATE UNIQUE INDEX events_active ON events(node_id,target_id,kind) WHERE resolved_at=0;
CREATE INDEX events_rearm ON events(node_id,target_id,kind,notified_at) WHERE notified_at>0;
CREATE INDEX events_timeline ON events(started_at DESC,id DESC);
CREATE INDEX events_node_timeline ON events(node_id,started_at DESC,id DESC);
CREATE INDEX events_target ON events(target_id) WHERE target_id<>0;
-- A target_id of 0 designates a node event, so a simple foreign key is unsuitable.
CREATE TRIGGER events_delete_target AFTER DELETE ON targets BEGIN
    DELETE FROM events WHERE target_id=OLD.id AND target_id<>0;
END;

CREATE TABLE alert_channels (
    channel TEXT PRIMARY KEY CHECK(channel IN ('telegram','webhook')),
    secret BLOB NOT NULL
);
CREATE TABLE alert_outbox (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    event_id INTEGER NOT NULL REFERENCES events(id) ON DELETE CASCADE,
    channel TEXT NOT NULL REFERENCES alert_channels(channel) ON DELETE CASCADE,
    phase TEXT NOT NULL CHECK(phase IN ('firing','resolved')),
    attempts INTEGER NOT NULL DEFAULT 0,
    due_at INTEGER NOT NULL,
    UNIQUE(event_id,channel,phase)
);
CREATE INDEX alert_outbox_fifo ON alert_outbox(channel,id);
