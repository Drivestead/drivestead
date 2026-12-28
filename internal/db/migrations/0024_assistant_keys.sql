-- +goose Up
-- Keys for AI assistants (MCP). A row marks an API key as one that works on
-- /mcp only. Its hash is made differently from an ordinary key's, so the
-- REST API refuses it even without this table.
CREATE TABLE assistant_keys (
  api_key_id INTEGER PRIMARY KEY REFERENCES api_keys(id) ON DELETE CASCADE
) STRICT;

-- +goose Down
DROP TABLE assistant_keys;
