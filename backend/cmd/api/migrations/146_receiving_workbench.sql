-- Procurement & Receiving Workflow Redesign, part 2: Receiving Workbench.
--   tw_shipments        one row per TW (新竹) tracking number - the unit the 3PL receives
--   cn_packages         one row per CN (1688) tracking number, grouped under a TW shipment
--   purchase_cn_packages  which Procurement Orders a CN package carries (many to many)
--   cn_package_items    expected / actual quantity per package and PO line
CREATE TABLE IF NOT EXISTS tw_shipments (
    id          SERIAL PRIMARY KEY,
    tw_number   VARCHAR(60) NOT NULL UNIQUE,
    exported_at TIMESTAMPTZ,
    exported_by INT REFERENCES users(id),
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS cn_packages (
    id                      SERIAL PRIMARY KEY,
    cn_number               VARCHAR(60) NOT NULL UNIQUE,
    tw_shipment_id          INT REFERENCES tw_shipments(id) ON DELETE SET NULL,
    note                    TEXT NOT NULL DEFAULT '',
    confirmed_at            TIMESTAMPTZ,
    confirmed_by            INT REFERENCES users(id),
    discrepancy_resolved_at TIMESTAMPTZ,
    discrepancy_resolved_by INT REFERENCES users(id),
    discrepancy_note        TEXT NOT NULL DEFAULT '',
    created_at              TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_cn_packages_tw ON cn_packages(tw_shipment_id);

CREATE TABLE IF NOT EXISTS purchase_cn_packages (
    purchase_id   INT NOT NULL REFERENCES purchases(id) ON DELETE CASCADE,
    cn_package_id INT NOT NULL REFERENCES cn_packages(id) ON DELETE CASCADE,
    PRIMARY KEY (purchase_id, cn_package_id)
);
CREATE INDEX IF NOT EXISTS idx_purchase_cn_packages_pkg ON purchase_cn_packages(cn_package_id);

CREATE TABLE IF NOT EXISTS cn_package_items (
    id               SERIAL PRIMARY KEY,
    cn_package_id    INT NOT NULL REFERENCES cn_packages(id) ON DELETE CASCADE,
    purchase_item_id INT NOT NULL REFERENCES purchase_items(id) ON DELETE CASCADE,
    expected_qty     INT NOT NULL DEFAULT 0 CHECK (expected_qty >= 0),
    actual_qty       INT CHECK (actual_qty IS NULL OR actual_qty >= 0),
    UNIQUE (cn_package_id, purchase_item_id)
);

CREATE TABLE IF NOT EXISTS cn_package_photos (
    id            SERIAL PRIMARY KEY,
    cn_package_id INT NOT NULL REFERENCES cn_packages(id) ON DELETE CASCADE,
    url           TEXT NOT NULL,
    created_by    INT REFERENCES users(id),
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Remaining quantity of a PO line that was closed by hand (counts as no longer incoming).
ALTER TABLE purchase_items ADD COLUMN IF NOT EXISTS closed_qty INT NOT NULL DEFAULT 0 CHECK (closed_qty >= 0);
-- A delivery batch created by confirming a CN package is its actual receiving record.
ALTER TABLE purchase_item_batches ADD COLUMN IF NOT EXISTS cn_package_id INT REFERENCES cn_packages(id) ON DELETE SET NULL;

-- Receiving tab. The 3PL gets this tab and none of purchases / purchase_requisitions (those pages show cost).
INSERT INTO roles (name) VALUES ('3pl') ON CONFLICT (name) DO NOTHING;
INSERT INTO role_tab_access (role_name, tab_key, access_level)
SELECT r, 'receiving', 'edit' FROM unnest(ARRAY['management', 'warehouse', '3pl']) AS r
ON CONFLICT (role_name, tab_key) DO NOTHING;
INSERT INTO role_tab_access (role_name, tab_key, access_level)
SELECT 'spv', 'receiving', 'view'
ON CONFLICT (role_name, tab_key) DO NOTHING;
