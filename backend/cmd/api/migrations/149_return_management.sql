-- Return Management (3PL return Excel import + exception handling). One row per 3PL return number (Excel column A).
--   status      exception = Pending Exceptions (needs a person), returned = Return History
--   resolution  auto (every item matched at import) or manual (a person resolved the exception)
--   reasons     why it is an exception: item_mismatch, not_shipped, multiple_orders
--   comparison  snapshot of the item comparison (order qty / expected qty / received qty / result per SKU), kept after resolving
--   lines       the Excel lines as imported
-- Marking an order Returned here never touches stock: inventory is still synchronised with the 3PL by hand.
CREATE TABLE IF NOT EXISTS return_records (
    id                  SERIAL PRIMARY KEY,
    return_no           TEXT NOT NULL,
    return_tracking     TEXT NOT NULL DEFAULT '',
    return_date         DATE NOT NULL,
    customer_name       TEXT NOT NULL DEFAULT '',
    customer_phone      TEXT NOT NULL DEFAULT '',
    order_ids           INT[] NOT NULL DEFAULT '{}',
    candidate_order_ids INT[] NOT NULL DEFAULT '{}',
    match_method        VARCHAR(20) NOT NULL DEFAULT '',
    manual_order        BOOLEAN NOT NULL DEFAULT false,
    status              VARCHAR(20) NOT NULL CHECK (status IN ('exception','returned')),
    resolution          VARCHAR(10) CHECK (resolution IN ('auto','manual')),
    reasons             TEXT[] NOT NULL DEFAULT '{}',
    lines               JSONB NOT NULL DEFAULT '[]',
    comparison          JSONB NOT NULL DEFAULT '[]',
    note                TEXT NOT NULL DEFAULT '',
    resolved_by         INT REFERENCES users(id),
    resolved_at         TIMESTAMPTZ,
    imported_by         INT REFERENCES users(id),
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_return_records_no ON return_records (upper(return_no));
CREATE INDEX IF NOT EXISTS idx_return_records_status_date ON return_records (status, return_date DESC);
CREATE INDEX IF NOT EXISTS idx_return_records_orders ON return_records USING gin (order_ids);
