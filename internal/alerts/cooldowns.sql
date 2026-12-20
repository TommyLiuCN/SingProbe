-- Incident retention may be as short as one day. Cooldowns can last a week
-- and must stay intact after older events have been purged.
CREATE TABLE alert_cooldowns (
    node_id INTEGER NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    target_id INTEGER NOT NULL,
    kind TEXT NOT NULL,
    notified_at INTEGER NOT NULL,
    PRIMARY KEY (node_id,target_id,kind)
) WITHOUT ROWID;
INSERT INTO alert_cooldowns(node_id,target_id,kind,notified_at)
    SELECT node_id,target_id,kind,max(notified_at)
    FROM events WHERE notified_at>0 GROUP BY node_id,target_id,kind;
CREATE INDEX alert_cooldowns_expiry ON alert_cooldowns(notified_at);
CREATE TRIGGER alert_cooldowns_delete_target AFTER DELETE ON targets BEGIN
    DELETE FROM alert_cooldowns WHERE target_id=OLD.id;
END;
DROP INDEX events_rearm;
