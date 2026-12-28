-- name: CreateOAuthClient :exec
INSERT INTO oauth_clients (id, name, redirect_uris, created_at) VALUES (?, ?, ?, ?);

-- name: GetOAuthClient :one
SELECT * FROM oauth_clients WHERE id = ?;

-- name: CountOAuthClients :one
SELECT count(*) FROM oauth_clients;

-- name: ApproveOAuthClient :exec
UPDATE oauth_clients SET approved_at = @now WHERE id = @id AND approved_at IS NULL;

-- name: DeleteUnapprovedOAuthClients :exec
DELETE FROM oauth_clients WHERE approved_at IS NULL AND created_at < @before;

-- name: DeleteOldestUnapprovedOAuthClient :execrows
DELETE FROM oauth_clients WHERE id = (
  SELECT c.id FROM oauth_clients c
  WHERE c.approved_at IS NULL AND c.created_at < @before
    AND NOT EXISTS (SELECT 1 FROM oauth_grants g WHERE g.client_id = c.id)
  ORDER BY c.created_at LIMIT 1);

-- name: MarkOAuthClientsInUse :exec
UPDATE oauth_clients SET approved_at = @now
WHERE EXISTS (SELECT 1 FROM oauth_grants g WHERE g.client_id = oauth_clients.id);

-- name: DeleteIdleOAuthClients :exec
DELETE FROM oauth_clients
WHERE approved_at < @before
  AND NOT EXISTS (SELECT 1 FROM oauth_grants g WHERE g.client_id = oauth_clients.id);

-- name: CreateOAuthGrant :one
INSERT INTO oauth_grants (user_id, client_id, redirect_host, created_at, expires_at)
VALUES (?, ?, ?, ?, ?) RETURNING id;

-- name: ActivateOAuthGrant :exec
UPDATE oauth_grants SET activated_at = @now WHERE id = @id;

-- name: TouchOAuthGrant :exec
UPDATE oauth_grants SET last_used_at = @now WHERE id = @id;

-- name: DeleteOAuthGrant :exec
DELETE FROM oauth_grants WHERE id = ?;

-- name: DeleteUserOAuthGrant :execrows
DELETE FROM oauth_grants WHERE id = ? AND user_id = ?;

-- name: DeleteUserOAuthGrants :exec
DELETE FROM oauth_grants WHERE user_id = ?;

-- name: DeleteStaleOAuthGrants :exec
DELETE FROM oauth_grants
WHERE oauth_grants.expires_at <= @now
   OR (oauth_grants.activated_at IS NULL AND oauth_grants.created_at < @pending_before)
   OR (oauth_grants.activated_at IS NOT NULL AND NOT EXISTS (
        SELECT 1 FROM oauth_tokens t WHERE t.grant_id = oauth_grants.id AND t.expires_at > @now));

-- name: CountUserOAuthGrants :one
SELECT count(*) FROM oauth_grants WHERE user_id = ?;

-- name: ListOAuthGrants :many
SELECT g.id, g.user_id, u.username, c.name, g.redirect_host, g.created_at, g.last_used_at, g.expires_at
FROM oauth_grants g
JOIN oauth_clients c ON c.id = g.client_id
JOIN users u ON u.id = g.user_id
WHERE g.activated_at IS NOT NULL AND (@all_users = 1 OR g.user_id = @user_id)
ORDER BY g.created_at DESC, g.id DESC;

-- name: CreateOAuthCode :exec
INSERT INTO oauth_codes (hash, grant_id, redirect_uri, challenge, expires_at) VALUES (?, ?, ?, ?, ?);

-- name: GetOAuthCode :one
SELECT sqlc.embed(oauth_codes), sqlc.embed(oauth_grants), sqlc.embed(users)
FROM oauth_codes
JOIN oauth_grants ON oauth_grants.id = oauth_codes.grant_id
JOIN users ON users.id = oauth_grants.user_id
WHERE oauth_codes.hash = ?;

-- name: UseOAuthCode :execrows
UPDATE oauth_codes SET used_at = @now WHERE hash = @hash AND used_at IS NULL;

-- name: CreateOAuthToken :exec
INSERT INTO oauth_tokens (hash, grant_id, kind, expires_at) VALUES (?, ?, ?, ?);

-- name: GetOAuthToken :one
SELECT sqlc.embed(oauth_tokens), sqlc.embed(oauth_grants), sqlc.embed(users), oauth_clients.name AS client_name
FROM oauth_tokens
JOIN oauth_grants ON oauth_grants.id = oauth_tokens.grant_id
JOIN oauth_clients ON oauth_clients.id = oauth_grants.client_id
JOIN users ON users.id = oauth_grants.user_id
WHERE oauth_tokens.hash = ?;

-- name: UseOAuthToken :execrows
UPDATE oauth_tokens SET used_at = @now WHERE hash = @hash AND used_at IS NULL;

-- name: DeleteGrantAccessTokens :exec
DELETE FROM oauth_tokens WHERE grant_id = ? AND kind = 'access';

-- name: TrimUsedRefreshTokens :exec
DELETE FROM oauth_tokens
WHERE oauth_tokens.grant_id = @grant_id AND oauth_tokens.kind = 'refresh'
  AND oauth_tokens.used_at IS NOT NULL AND oauth_tokens.hash NOT IN (
  SELECT t.hash FROM oauth_tokens t
  WHERE t.grant_id = @grant_id AND t.kind = 'refresh' AND t.used_at IS NOT NULL
  ORDER BY t.used_at DESC LIMIT @keep);

-- name: DeleteExpiredOAuthTokens :exec
DELETE FROM oauth_tokens WHERE expires_at <= @now;
