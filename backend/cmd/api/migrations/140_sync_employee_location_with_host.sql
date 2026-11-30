-- Employees linked to a Host follow that Host's Location (matched by name; Employee Locations are a separate list).
-- One-time backfill for hosts moved before handlers/hosts.go started syncing on update.
UPDATE employees e SET location_id = el.id
FROM hosts ho
JOIN host_locations hl ON hl.id = ho.location_id
JOIN employee_locations el ON lower(el.name) = lower(hl.name) AND el.is_active
WHERE e.host_id = ho.id AND e.location_id <> el.id;
