-- Procurement & Receiving Workflow Redesign, part 1: Purchase Requisitions become draft-only.
-- Status workflow is now draft -> order -> completed:
--   pending_contact (Submit was removed; no POs exist yet) -> draft
--   ordered (POs exist)                                    -> order
--   completed                                              unchanged
UPDATE purchase_requisitions SET status = 'draft' WHERE status = 'pending_contact';
UPDATE purchase_requisitions SET status = 'order' WHERE status = 'ordered';

-- The supplier's order number (mainly the 1688 order number) typed on each supplier section. It becomes the
-- Procurement Order Number when the requisition is confirmed, and stays editable afterwards.
ALTER TABLE purchase_requisition_suppliers ADD COLUMN IF NOT EXISTS order_number VARCHAR(30);
