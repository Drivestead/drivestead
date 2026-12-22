-- Email and push are tracked separately, so one that fails is retried without
-- repeating the other. The existing last_notified_* columns now mean push.
-- Additive: two columns per table. What was already sent counts as sent on
-- both, so nothing is repeated after the upgrade.

-- +goose Up
ALTER TABLE reminders ADD COLUMN email_notified_state TEXT CHECK (email_notified_state IN ('upcoming','due','overdue'));
ALTER TABLE reminders ADD COLUMN email_notified_at INTEGER;
ALTER TABLE documents ADD COLUMN email_notified_state TEXT CHECK (email_notified_state IN ('upcoming','due','overdue'));
ALTER TABLE documents ADD COLUMN email_notified_at INTEGER;
UPDATE reminders SET email_notified_state = last_notified_state, email_notified_at = last_notified_at;
UPDATE documents SET email_notified_state = last_notified_state, email_notified_at = last_notified_at;

-- +goose Down
ALTER TABLE reminders DROP COLUMN email_notified_state;
ALTER TABLE reminders DROP COLUMN email_notified_at;
ALTER TABLE documents DROP COLUMN email_notified_state;
ALTER TABLE documents DROP COLUMN email_notified_at;
