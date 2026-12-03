-- Empty shipping batch B711-20261203-002 and put its orders back to Pending.
-- Mirrors the app's releaseFromBatch (order_edit.go): batch membership removed (kept in
-- shipping_batch_removals), status back to pending, platform/tracking numbers cleared, and the
-- RESERVED FIFO cost handed back to its layers. Stock (stock_buckets / stock_movements) is not touched.
--
-- Orders that already shipped (status shipped/delivered, or a shipment_deducted movement) are NOT
-- touched: their stock and final cost are booked. They are listed in step 0 for a decision.
--
-- Run STEP 0 first and read it. Then run the rest as one block. It ends in ROLLBACK: check the
-- verification output, then change the last line to COMMIT and run again.

-- STEP 0: what is in the batch
SELECT o.status,
       EXISTS (SELECT 1 FROM stock_movements sm WHERE sm.order_id = o.id AND sm.event_type = 'shipment_deducted') AS stock_deducted,
       COUNT(*) AS orders
FROM shipping_batch_orders sbo
JOIN shipping_batches b ON b.id = sbo.batch_id
JOIN orders o ON o.id = sbo.order_id
WHERE b.batch_no = 'B711-20261203-002'
GROUP BY 1, 2 ORDER BY 1, 2;

BEGIN;

CREATE TEMP TABLE _todo ON COMMIT DROP AS
SELECT o.id AS order_id, o.status AS old_status, sbo.batch_id, b.batch_no
FROM shipping_batch_orders sbo
JOIN shipping_batches b ON b.id = sbo.batch_id
JOIN orders o ON o.id = sbo.order_id
WHERE b.batch_no = 'B711-20261203-002'
  AND o.status IN ('pending', 'processing', 'ready_to_ship')
  AND NOT EXISTS (SELECT 1 FROM stock_movements sm WHERE sm.order_id = o.id AND sm.event_type = 'shipment_deducted');

SELECT old_status, COUNT(*) AS will_be_removed FROM _todo GROUP BY 1;

SELECT 1 FROM orders WHERE id IN (SELECT order_id FROM _todo) FOR UPDATE;

-- 1. give the reserved (not yet shipped) FIFO cost back to its layers
UPDATE cost_layers l SET qty_remaining = l.qty_remaining + r.q
FROM (SELECT layer_id, SUM(qty) AS q FROM cost_allocations
      WHERE order_id IN (SELECT order_id FROM _todo) AND state = 'reserved' GROUP BY layer_id) r
WHERE l.id = r.layer_id;

UPDATE cost_allocations SET state = 'released', updated_at = now()
WHERE order_id IN (SELECT order_id FROM _todo) AND state = 'reserved';

-- items must be reservable again at the next export (otherwise they would ship with COGS 0)
UPDATE order_items SET cost_reserved_at = NULL, cogs_uncosted_qty = 0
WHERE order_id IN (SELECT order_id FROM _todo) AND cogs_finalized_at IS NULL;

-- 2. status history
INSERT INTO order_status_log (order_id, status_from, status_to, changed_by, reason)
SELECT order_id, old_status, 'pending', NULL, 'removed from batch ' || batch_no || ' (insufficient Actual Stock, manual cleanup)'
FROM _todo WHERE old_status <> 'pending';

-- 3. keep the removal on record, then leave the batch
INSERT INTO shipping_batch_removals (batch_id, order_id, removed_by, last_error)
SELECT sbo.batch_id, sbo.order_id, NULL, sbo.last_error
FROM shipping_batch_orders sbo WHERE sbo.order_id IN (SELECT order_id FROM _todo);

DELETE FROM shipping_batch_orders WHERE order_id IN (SELECT order_id FROM _todo);

-- 4. back to Pending, un-exported
UPDATE orders SET status = 'pending', exported_at = NULL, platform_order_no = NULL, tracking_number = NULL, updated_at = now()
WHERE id IN (SELECT order_id FROM _todo);

-- verification
SELECT 'orders left in batch' AS check_name, COUNT(*) AS n
FROM shipping_batch_orders sbo JOIN shipping_batches b ON b.id = sbo.batch_id WHERE b.batch_no = 'B711-20261203-002'
UNION ALL
SELECT 'removed orders now pending', COUNT(*) FROM orders WHERE id IN (SELECT order_id FROM _todo) AND status = 'pending'
UNION ALL
SELECT 'reserved allocations still open', COUNT(*) FROM cost_allocations WHERE order_id IN (SELECT order_id FROM _todo) AND state = 'reserved';

ROLLBACK;  -- change to COMMIT once the numbers above look right
