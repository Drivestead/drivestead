-- Fuel economy drop alert. Additive only: columns with defaults and one new
-- table. No existing value is changed.

-- +goose Up
-- The alert's switch, threshold and channels, per user. A NULL email choice
-- follows the account's email switch, like the other reminder kinds.
ALTER TABLE users ADD COLUMN economy_alert INTEGER NOT NULL DEFAULT 1 CHECK (economy_alert IN (0,1));
ALTER TABLE users ADD COLUMN economy_alert_pct INTEGER NOT NULL DEFAULT 15 CHECK (economy_alert_pct BETWEEN 5 AND 50);
ALTER TABLE users ADD COLUMN economy_alert_email INTEGER CHECK (economy_alert_email IN (0,1));
ALTER TABLE users ADD COLUMN economy_alert_push INTEGER NOT NULL DEFAULT 1 CHECK (economy_alert_push IN (0,1));

-- A tank that shouldn't count toward the alert (towing, a roof box). Economy
-- and cost figures still include it.
ALTER TABLE fuel_logs ADD COLUMN unusual INTEGER NOT NULL DEFAULT 0 CHECK (unusual IN (0,1));

-- One row while a vehicle is in a drop it has been alerted about. It is
-- removed when the economy recovers, which arms the alert again.
CREATE TABLE economy_alerts (
  vehicle_id   INTEGER PRIMARY KEY REFERENCES vehicles(id) ON DELETE CASCADE,
  raised_at    INTEGER NOT NULL,
  dismissed_at INTEGER,
  push_owed    INTEGER NOT NULL CHECK (push_owed IN (0,1)),
  email_owed   INTEGER NOT NULL CHECK (email_owed IN (0,1))
) STRICT;

-- +goose Down
DROP TABLE economy_alerts;
ALTER TABLE fuel_logs DROP COLUMN unusual;
ALTER TABLE users DROP COLUMN economy_alert_push;
ALTER TABLE users DROP COLUMN economy_alert_email;
ALTER TABLE users DROP COLUMN economy_alert_pct;
ALTER TABLE users DROP COLUMN economy_alert;
