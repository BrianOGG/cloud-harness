-- A schedule fires either every `minutes` or on a five-field Cron expression
-- evaluated in `timezone` (IANA name; empty means the server's local zone).
-- Cron rows keep minutes=1 to satisfy the original CHECK; it is not used.
ALTER TABLE skill_schedules ADD COLUMN cron TEXT NOT NULL DEFAULT '';
ALTER TABLE skill_schedules ADD COLUMN timezone TEXT NOT NULL DEFAULT '';
