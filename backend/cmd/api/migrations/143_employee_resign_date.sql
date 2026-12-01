-- Resignation date (Employee List): an Inactive (resigned / fired) employee has a last day. Shift Schedule hides them from the
-- month after it, Payroll prorates the month it falls in; attendance records are never touched.
ALTER TABLE employees ADD COLUMN resign_date DATE;

-- Employees already marked resigned / fired: the day their record was last updated (Asia/Jakarta), as agreed with the client.
UPDATE employees SET resign_date = (updated_at AT TIME ZONE 'Asia/Jakarta')::date
WHERE status IN ('resigned','fired') AND resign_date IS NULL;
