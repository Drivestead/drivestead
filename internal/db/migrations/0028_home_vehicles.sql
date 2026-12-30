-- +goose Up
-- How a user's vehicles look at the top of Home. Additive: one column, the
-- same for everyone until they choose another.
ALTER TABLE users ADD COLUMN home_vehicles TEXT NOT NULL DEFAULT 'road' CHECK (home_vehicles IN ('road','bars','photos','table'));

-- +goose Down
ALTER TABLE users DROP COLUMN home_vehicles;
