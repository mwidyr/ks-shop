-- Supplier Source (dropdown managed from the Supplier Profile), a Source per requisition, and the 1688 bulk ordering
-- integration (SKU mapping + shared shipping information).
CREATE TABLE IF NOT EXISTS supplier_sources (
    id         SERIAL PRIMARY KEY,
    name       VARCHAR(100) NOT NULL UNIQUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
UPDATE suppliers SET source = TRIM(source) WHERE source IS NOT NULL AND source <> TRIM(source);
INSERT INTO supplier_sources (name) SELECT DISTINCT source FROM suppliers WHERE COALESCE(source, '') <> '' ON CONFLICT (name) DO NOTHING;
INSERT INTO supplier_sources (name) VALUES ('1688') ON CONFLICT (name) DO NOTHING;

-- Existing requisitions keep a NULL Source (no restriction); a new requisition must choose one.
ALTER TABLE purchase_requisitions ADD COLUMN IF NOT EXISTS supplier_source VARCHAR(100);

-- 1688 SKU mapping: only used to build the 1688 bulk order Excel. It never touches product / SKU / stock / cost data.
CREATE TABLE IF NOT EXISTS sku_1688_mappings (
    variant_id INT PRIMARY KEY REFERENCES product_variants(id) ON DELETE CASCADE,
    item_ref   TEXT NOT NULL DEFAULT '',  -- 1688 product id or link
    spec1      TEXT NOT NULL DEFAULT '',
    spec2      TEXT NOT NULL DEFAULT '',
    updated_by INT REFERENCES users(id),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Shipping information shared by the whole system (one row), used by every 1688 export.
CREATE TABLE IF NOT EXISTS shipping_1688 (
    id             INT PRIMARY KEY CHECK (id = 1),
    recipient_name TEXT NOT NULL DEFAULT '',
    phone          TEXT NOT NULL DEFAULT '',
    address        TEXT NOT NULL DEFAULT '',
    updated_by     INT REFERENCES users(id),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);
INSERT INTO shipping_1688 (id) VALUES (1) ON CONFLICT (id) DO NOTHING;

-- The 1688 SKU Mapping page: same access as Procurement Orders.
INSERT INTO role_tab_access (role_name, tab_key, access_level)
SELECT role_name, 'mapping_1688', access_level FROM role_tab_access WHERE tab_key = 'purchases'
ON CONFLICT (role_name, tab_key) DO NOTHING;
