-- Reopen Receiving (superuser, before WMS export) must undo exactly the stock record a Confirm created.
-- receiving_confirmation_items.batch_id links each confirmed line to its delivery batch (set at Confirm).
-- Confirmations made before this column existed have NULL; the reopen finds their batch by the line, the
-- confirmation time and the quantity (both are written in the same transaction, so they match exactly).
ALTER TABLE receiving_confirmation_items ADD COLUMN IF NOT EXISTS batch_id INT REFERENCES purchase_item_batches(id) ON DELETE SET NULL;
