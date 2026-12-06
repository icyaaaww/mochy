-- cron is a wall-clock rule, five fields, and time_zone the IANA name of
-- the zone it runs in, kept from the monitor's creation; both are '' for
-- a monitor on an interval or at one time.
ALTER TABLE monitors ADD COLUMN cron text NOT NULL DEFAULT '';
ALTER TABLE monitors ADD COLUMN time_zone text NOT NULL DEFAULT '';
