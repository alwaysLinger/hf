-- INSERT lead, then only when rows affected = 1, INSERT outbox in the same transaction.
INSERT INTO leads(tenant,id,created_us) VALUES(?,?,?) ON CONFLICT(tenant,id) DO NOTHING;
-- Use version=1 for success or 0 for an intentional second-write CHECK failure.
INSERT INTO outbox(tenant,id,version) VALUES(?,?,?);
-- Bind lease_until_us = now_us + 5000000, then now_us. Close the cursor before sending.
UPDATE outbox SET lease_us=?,attempts=attempts+1 WHERE rowid=(SELECT rowid FROM outbox WHERE done=0 AND lease_us<=? ORDER BY rowid LIMIT 1) RETURNING tenant,id,attempts;
-- Persist a local simulated notification in a separate transaction.
INSERT INTO notifications(tenant,id,delivered_us) VALUES(?,?,?) ON CONFLICT(tenant,id) DO NOTHING;
-- Compare the attempt number to prevent stale acknowledgement.
UPDATE outbox SET done=1,lease_us=0 WHERE tenant=? AND id=? AND attempts=? AND done=0;
