-- +goose Up
CREATE TABLE reminders (
  id                INTEGER PRIMARY KEY,
  user_id           INTEGER NOT NULL,
  vehicle_id        INTEGER NOT NULL,
  title             TEXT NOT NULL CHECK (length(title) BETWEEN 1 AND 120),
  service_type_id   INTEGER,
  due_mode          TEXT NOT NULL CHECK (due_mode IN ('distance','date','either')),
  due_odometer      INTEGER CHECK (due_odometer >= 0),
  due_date          TEXT CHECK (due_date IS NULL OR date(due_date) = due_date),
  interval_distance INTEGER CHECK (interval_distance > 0),
  interval_months   INTEGER CHECK (interval_months > 0),
  completed_at      INTEGER,
  last_notified_state TEXT CHECK (last_notified_state IN ('upcoming','due','overdue')),
  last_notified_at  INTEGER,
  notes             TEXT,
  created_at        INTEGER NOT NULL,
  updated_at        INTEGER NOT NULL,
  CHECK ((due_mode = 'distance' AND due_odometer IS NOT NULL)
      OR (due_mode = 'date'     AND due_date     IS NOT NULL)
      OR (due_mode = 'either'   AND due_odometer IS NOT NULL AND due_date IS NOT NULL)),
  FOREIGN KEY (vehicle_id, user_id)      REFERENCES vehicles(id, user_id)      ON DELETE CASCADE,
  FOREIGN KEY (service_type_id, user_id) REFERENCES service_types(id, user_id) ON DELETE RESTRICT
) STRICT;
CREATE INDEX reminders_vehicle ON reminders(vehicle_id, completed_at);

-- +goose Down
DROP TABLE reminders;
