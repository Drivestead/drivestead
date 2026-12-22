-- +goose Up
-- Scheduled, user-defined reports. Additive only: no existing table changes.
--
-- metrics holds an ordered JSON array of metric keys. The catalogue of valid
-- keys lives in Go (internal/report) and is checked on save, so new metrics
-- need no schema change.
CREATE TABLE reports (
  id               INTEGER PRIMARY KEY,
  user_id          INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  name             TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 120),
  metrics          TEXT NOT NULL CHECK (json_valid(metrics) AND json_type(metrics) = 'array'),
  vehicle_scope    TEXT NOT NULL CHECK (vehicle_scope IN ('all','selected')),
  period_kind      TEXT NOT NULL CHECK (period_kind IN ('previous_week','previous_month','previous_quarter',
                                        'previous_year','month_to_date','year_to_date','last_n_days')),
  period_days      INTEGER CHECK (period_days BETWEEN 1 AND 3660),
  compare_previous INTEGER NOT NULL DEFAULT 0 CHECK (compare_previous IN (0,1)),
  per_vehicle      INTEGER NOT NULL DEFAULT 0 CHECK (per_vehicle IN (0,1)),
  frequency        TEXT NOT NULL CHECK (frequency IN ('none','weekly','monthly','quarterly','yearly')),
  day_of_week      INTEGER CHECK (day_of_week BETWEEN 0 AND 6),   -- 0 = Sunday
  day_of_month     INTEGER CHECK (day_of_month BETWEEN 0 AND 28), -- 0 = last day of the month
  send_hour        INTEGER NOT NULL DEFAULT 7 CHECK (send_hour BETWEEN 0 AND 23),
  attach_csv       INTEGER NOT NULL DEFAULT 0 CHECK (attach_csv IN (0,1)),
  enabled          INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0,1)),
  next_run_at      INTEGER,  -- Unix seconds; NULL when not scheduled
  last_run_at      INTEGER,
  created_at       INTEGER NOT NULL,
  updated_at       INTEGER NOT NULL,
  CHECK ((period_kind = 'last_n_days') = (period_days IS NOT NULL)),
  CHECK (frequency <> 'weekly' OR day_of_week IS NOT NULL),
  CHECK (frequency NOT IN ('monthly','quarterly','yearly') OR day_of_month IS NOT NULL),
  UNIQUE (id, user_id)
) STRICT;
CREATE INDEX reports_user ON reports(user_id);
CREATE INDEX reports_due ON reports(next_run_at) WHERE next_run_at IS NOT NULL;

-- Vehicles picked for a report with vehicle_scope = 'selected'. Access is
-- re-checked on every run, so a vehicle the owner can no longer see (for
-- example a revoked share) silently drops out of the report.
CREATE TABLE report_vehicles (
  report_id  INTEGER NOT NULL REFERENCES reports(id) ON DELETE CASCADE,
  vehicle_id INTEGER NOT NULL REFERENCES vehicles(id) ON DELETE CASCADE,
  PRIMARY KEY (report_id, vehicle_id)
) STRICT;
CREATE INDEX report_vehicles_vehicle ON report_vehicles(vehicle_id);

-- One row per generated report. result_json is a snapshot of the numbers, so
-- history does not change when old records are later edited.
CREATE TABLE report_runs (
  id           INTEGER PRIMARY KEY,
  report_id    INTEGER NOT NULL,
  user_id      INTEGER NOT NULL,
  period_start TEXT NOT NULL CHECK (date(period_start) = period_start),
  period_end   TEXT NOT NULL CHECK (date(period_end) = period_end), -- inclusive last day
  source       TEXT NOT NULL CHECK (source IN ('schedule','manual')),
  status       TEXT NOT NULL CHECK (status IN ('sent','failed','no_email')),
  result_json  TEXT NOT NULL CHECK (json_valid(result_json)),
  error        TEXT,
  created_at   INTEGER NOT NULL,
  FOREIGN KEY (report_id, user_id) REFERENCES reports(id, user_id) ON DELETE CASCADE
) STRICT;
CREATE INDEX report_runs_report ON report_runs(report_id, id);

-- +goose Down
DROP TABLE report_runs;
DROP TABLE report_vehicles;
DROP TABLE reports;
