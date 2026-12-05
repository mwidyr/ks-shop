-- Receiving Workbench v2: receiving is by Procurement Order, the TW number only identifies the physical shipment.
--   receiving_confirmations       one row per (PO, TW shipment): a draft until confirmed, then immutable. It is the unit of
--                                 WMS export, so a TW-level and a PO-level export share the same records.
--   receiving_confirmation_items  the quantity received per PO line in that confirmation (the batch holds the stock/FIFO record)
-- A PO is fully received when every one of its CN packages sits in a TW shipment that has a confirmation for the PO.
CREATE TABLE IF NOT EXISTS receiving_confirmations (
    id             SERIAL PRIMARY KEY,
    purchase_id    INT NOT NULL REFERENCES purchases(id) ON DELETE CASCADE,
    tw_shipment_id INT NOT NULL REFERENCES tw_shipments(id) ON DELETE CASCADE,
    note           TEXT NOT NULL DEFAULT '',
    confirmed_at   TIMESTAMPTZ,
    confirmed_by   INT REFERENCES users(id),
    exported_at    TIMESTAMPTZ,
    exported_by    INT REFERENCES users(id),
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (purchase_id, tw_shipment_id)
);
CREATE INDEX IF NOT EXISTS idx_receiving_conf_tw ON receiving_confirmations(tw_shipment_id);

CREATE TABLE IF NOT EXISTS receiving_confirmation_items (
    id               SERIAL PRIMARY KEY,
    confirmation_id  INT NOT NULL REFERENCES receiving_confirmations(id) ON DELETE CASCADE,
    purchase_item_id INT NOT NULL REFERENCES purchase_items(id) ON DELETE CASCADE,
    qty              INT NOT NULL DEFAULT 0 CHECK (qty >= 0),
    UNIQUE (confirmation_id, purchase_item_id)
);

-- Exception Handling outcome: "Supplier Reshipment" parks the order in the Pending Reshipment tab (still an exception);
-- "Close Order" completes it with the difference kept.
ALTER TABLE purchases ADD COLUMN IF NOT EXISTS reshipment_at TIMESTAMPTZ;
ALTER TABLE purchases ADD COLUMN IF NOT EXISTS exception_closed_at TIMESTAMPTZ;
