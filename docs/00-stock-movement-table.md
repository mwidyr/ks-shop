# Stock Movement Reference Table

> Source of truth for stock logic since the Shipping Workbench (client Q&A, Question 4).
> The earlier checkout/reserve/pick model described in older docs is superseded.

## Fields (per product variant)

| Field | DB column | Meaning |
|---|---|---|
| **Actual** | `stock_buckets.available_stock` | Physical stock in the warehouse. Only this can be fulfilled through the 3PL. |
| **Incoming** | `stock_buckets.incoming_stock` | Purchased, not yet received. Sellable, but cannot be shipped. |
| **Ordered** | *derived* | Customer quantity not yet shipped: items on orders in `pending`, `processing`, `ready_to_ship`. Never stored (`orderedByVariantSQL`). |
| **Available** | *derived* | `Actual + Incoming - Ordered`. Negative = oversold. |
| Broken | `stock_buckets.broken_stock` | Damaged / non-resellable returns. |

`reserve_stock` and `order_stock` are no longer used (`order_stock` is always 0).

## Movement table

| Event | Actual | Incoming | Ordered | Available |
|---|---|---|---|---|
| Customer places an order | - | - | +qty | -qty |
| Shipping batch created / Excel exported / platform result imported | - | - | - | - |
| Purchase order confirmed | - | +qty | - | +qty |
| Purchase received | +qty | -qty | - | - |
| **3PL confirms shipment** (status `shipped`) | **-qty** | - | -qty | - |
| Delivery confirmed (`delivered`) | - | - | - | - |
| Order cancelled before shipment | - | - | -qty | +qty |
| Return requested (order `return`), goods not received | - | - | - | - |
| Returned goods received, resellable | +qty | - | - | +qty |
| Returned goods received, damaged | - (Broken +qty) | - | - | - |

## Rules

- Actual is deducted **once** per (order, variant): the unique index `uq_stock_movements_once` on
  `stock_movements` makes a repeated shipment import / click a no-op (`deductShipmentStock`).
- A returned item is restocked once per (order, variant) via `POST /orders/{id}/return-received`.
- A shipped order cannot be cancelled; it follows the return process.
- Shipping batches **allocate** physical stock (an order in a batch that has not shipped or been
  cancelled holds its quantity) without changing any field; allocation is derived, never stored.
  Allocatable = Actual - quantity held by unshipped batch orders. An order is only batchable if its
  whole quantity fits.
- Every change is a row in `stock_movements`, written in the same transaction as the stock update.

## Order statuses

`pending` (New) -> `processing` -> `ready_to_ship` -> `shipped` -> `delivered` (Completed);
final: `delivered`, `cancelled`, `return` (Returned).
- `processing`: the batch's initial shipping Excel was exported.
- `ready_to_ship`: the platform result was imported and the order matched.
- `shipped`: the 3PL confirmed actual shipment.

## 3PL-owned Actual (flag `ACTUAL_STOCK_FROM_3PL`, default on)

Actual is synced from the 3PL inventory import (`TPLApply`), which overwrites it. With the flag on:

- Purchase received: Incoming -qty only, Actual is not raised.
- Shipment (`shipped`), returned goods received, unclaimed return: the `stock_movements` row is still written (once-only guard and audit trail) but Actual is not changed. Ordered still drops on shipment.
- Manual edit of Actual (Inventory page, product variant form): Superuser only. Incoming stays editable as before.
- Set `ACTUAL_STOCK_FROM_3PL=false` to restore the old movement-driven Actual.
- Still to do: deduct cancelled / manually closed remaining PO quantity from Incoming (comes with the Receiving Workbench).

## Export-time stock guard (Shipping Workbench)

- Ready to Export (create batch) allocates Actual oldest shipment first, whole shipments only (unchanged).
- The initial (platform) file and the 3PL packing file re-check Actual at export time (`shipping_stock_guard.go`): `GET .../export-rows` leaves a shipment out, with a `blocked` list, when any item is short; `POST .../exports` answers 409 if one of its orders is short now.
- While the 3PL owns Actual, allocatable stock also subtracts units shipped after the latest 3PL import (`inventory_sync_log`, written by `TPLApply`; migration 144 seeds a baseline at deploy).
