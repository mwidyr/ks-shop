-- One row per 3PL inventory import. While Actual Stock is owned by the 3PL (ACTUAL_STOCK_FROM_3PL),
-- shipments booked after the latest import are not in Actual yet, so stock checks subtract them.
CREATE TABLE IF NOT EXISTS inventory_sync_log (
    id           SERIAL PRIMARY KEY,
    applied_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    user_id      INT,
    rows_changed INT NOT NULL DEFAULT 0,
    note         TEXT
);
-- Baseline: everything shipped before this deploy was already deducted from Actual by the old logic.
INSERT INTO inventory_sync_log (note) SELECT 'baseline at deploy' WHERE NOT EXISTS (SELECT 1 FROM inventory_sync_log);
