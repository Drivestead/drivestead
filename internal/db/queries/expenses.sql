-- name: ListExpenseCategories :many
SELECT * FROM expense_categories WHERE user_id = ? ORDER BY archived_at IS NOT NULL, name;

-- name: GetExpenseCategory :one
SELECT * FROM expense_categories WHERE id = @id AND user_id = @user_id;

-- name: CreateExpenseCategory :one
INSERT INTO expense_categories (user_id, name, shared) VALUES (@user_id, @name, @shared) RETURNING *;

-- name: UpdateExpenseCategory :one
UPDATE expense_categories SET name = @name, shared = @shared, archived_at = @archived_at
WHERE id = @id AND user_id = @user_id RETURNING *;

-- name: ListVehicleExpenses :many
SELECT expenses.*, expense_categories.name AS category_name, expense_categories.shared AS category_shared
FROM expenses JOIN expense_categories ON expense_categories.id = expenses.category_id
WHERE expenses.vehicle_id = @vehicle_id AND expenses.user_id = @user_id
ORDER BY expenses.expense_date DESC, expenses.id DESC;

-- name: ListAccessibleExpenses :many
-- Every expense the user may see: all of their own vehicles', plus shared
-- categories only on vehicles shared with them.
SELECT expenses.*, expense_categories.name AS category_name, expense_categories.shared AS category_shared
FROM expenses
JOIN expense_categories ON expense_categories.id = expenses.category_id
JOIN vehicle_access ON vehicle_access.vehicle_id = expenses.vehicle_id AND vehicle_access.user_id = ?
WHERE vehicle_access.level = 'owner' OR expense_categories.shared = 1
ORDER BY expenses.vehicle_id, expenses.expense_date, expenses.id;

-- name: GetExpense :one
-- Not scoped to a user: callers must authorise through the vehicle access
-- check before using the row.
SELECT expenses.*, expense_categories.name AS category_name, expense_categories.shared AS category_shared
FROM expenses JOIN expense_categories ON expense_categories.id = expenses.category_id
WHERE expenses.id = ?;

-- name: CreateExpense :one
INSERT INTO expenses (user_id, vehicle_id, category_id, expense_date, amount_cents, odometer,
  vendor, notes, created_by, created_at, updated_at)
VALUES (@user_id, @vehicle_id, @category_id, @expense_date, @amount_cents, @odometer,
  @vendor, @notes, @created_by, @now, @now)
RETURNING id;

-- name: UpdateExpense :execrows
UPDATE expenses SET
  category_id = @category_id, expense_date = @expense_date, amount_cents = @amount_cents,
  odometer = @odometer, vendor = @vendor, notes = @notes, updated_at = @now
WHERE id = @id AND user_id = @user_id;

-- name: DeleteExpense :execrows
DELETE FROM expenses WHERE id = @id AND user_id = @user_id;

-- name: ListVehicleRecurrences :many
SELECT expense_recurrences.*, expense_categories.name AS category_name
FROM expense_recurrences JOIN expense_categories ON expense_categories.id = expense_recurrences.category_id
WHERE expense_recurrences.vehicle_id = @vehicle_id AND expense_recurrences.user_id = @user_id
ORDER BY expense_recurrences.next_date IS NULL, expense_recurrences.next_date, expense_recurrences.id;

-- name: GetRecurrence :one
SELECT * FROM expense_recurrences WHERE id = @id AND user_id = @user_id;

-- name: CreateRecurrence :one
INSERT INTO expense_recurrences (user_id, vehicle_id, category_id, amount_cents, interval_months,
  start_date, end_date, next_date, vendor, notes, created_at, updated_at)
VALUES (@user_id, @vehicle_id, @category_id, @amount_cents, @interval_months,
  @start_date, @end_date, @start_date, @vendor, @notes, @now, @now)
RETURNING *;

-- name: UpdateRecurrence :one
UPDATE expense_recurrences SET
  category_id = @category_id, amount_cents = @amount_cents, end_date = @end_date,
  vendor = @vendor, notes = @notes, updated_at = @now
WHERE id = @id AND user_id = @user_id
RETURNING *;

-- name: DeleteRecurrence :execrows
DELETE FROM expense_recurrences WHERE id = @id AND user_id = @user_id;

-- name: ListDueRecurrences :many
-- Every active recurrence due on or before @max_date (the latest "today"
-- anywhere); the caller re-checks against the owner's own time zone.
SELECT expense_recurrences.*, users.timezone AS owner_timezone
FROM expense_recurrences JOIN users ON users.id = expense_recurrences.user_id
WHERE expense_recurrences.next_date IS NOT NULL AND expense_recurrences.next_date <= CAST(@max_date AS TEXT)
  AND (expense_recurrences.end_date IS NULL OR expense_recurrences.next_date <= expense_recurrences.end_date)
  AND (CAST(@only_id AS INTEGER) = 0 OR expense_recurrences.id = CAST(@only_id AS INTEGER))
ORDER BY expense_recurrences.id;

-- name: SetRecurrenceNext :exec
UPDATE expense_recurrences SET next_date = @next_date WHERE id = @id AND user_id = @user_id;

-- name: CreateRecurringExpense :exec
INSERT INTO expenses (user_id, vehicle_id, category_id, expense_date, amount_cents, vendor, notes,
  recurrence_id, occurrence_date, created_at, updated_at)
VALUES (@user_id, @vehicle_id, @category_id, @occurrence_date, @amount_cents, @vendor, @notes,
  @recurrence_id, @occurrence_date, @now, @now)
ON CONFLICT (recurrence_id, occurrence_date) WHERE recurrence_id IS NOT NULL DO NOTHING;

-- name: ExpenseRef :one
-- For the access check; private = the category is not shared.
SELECT expenses.vehicle_id, expenses.user_id, expenses.created_by,
  CAST(expense_categories.shared = 0 AS INTEGER) AS private
FROM expenses JOIN expense_categories ON expense_categories.id = expenses.category_id
WHERE expenses.id = ?;

-- name: RecurrenceRef :one
SELECT vehicle_id, user_id FROM expense_recurrences WHERE id = ?;

-- name: PrivateExpenseIDs :many
-- A vehicle's expenses in categories that are not shared.
SELECT expenses.id FROM expenses
JOIN expense_categories ON expense_categories.id = expenses.category_id
WHERE expenses.vehicle_id = @vehicle_id AND expenses.user_id = @user_id AND expense_categories.shared = 0;
