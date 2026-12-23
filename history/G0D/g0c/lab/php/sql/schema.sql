PRAGMA journal_mode=WAL;
PRAGMA synchronous=NORMAL;
PRAGMA busy_timeout=5000;
PRAGMA foreign_keys=ON;

CREATE TABLE IF NOT EXISTS leads (
    tenant TEXT NOT NULL, id TEXT NOT NULL, created_us INTEGER NOT NULL,
    PRIMARY KEY (tenant, id)
);
CREATE TABLE IF NOT EXISTS outbox (
    tenant TEXT NOT NULL, id TEXT NOT NULL,
    version INTEGER NOT NULL CHECK (version = 1),
    done INTEGER NOT NULL DEFAULT 0 CHECK (done IN (0, 1)),
    lease_us INTEGER NOT NULL DEFAULT 0,
    attempts INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (tenant, id),
    FOREIGN KEY (tenant, id) REFERENCES leads(tenant, id)
);
CREATE INDEX IF NOT EXISTS outbox_pending ON outbox(done) WHERE done=0;
CREATE TABLE IF NOT EXISTS notifications (
    tenant TEXT NOT NULL, id TEXT NOT NULL, delivered_us INTEGER NOT NULL,
    PRIMARY KEY (tenant, id),
    FOREIGN KEY (tenant, id) REFERENCES outbox(tenant, id)
);
