-- name: CreateRefreshToken :one
-- Starts a session no earlier than the user's revocation point, which RevokeUserTokens puts at
-- the next whole second: a session the revoking transaction itself starts (the new session of a
-- password change) is dated there and stays valid. Returns the session's auth_time.
INSERT INTO auth.refresh_tokens (token_hash, project_number, tenant_id, uid, sign_in_provider, custom_claims, auth_time, created_at)
SELECT @token_hash, u.project_number, u.tenant_id, u.uid, @sign_in_provider, sqlc.narg(custom_claims),
       GREATEST(now(), u.tokens_valid_after), GREATEST(now(), u.tokens_valid_after)
FROM auth.users u
WHERE u.project_number = @project_number AND u.tenant_id = @tenant_id AND u.uid = @uid
RETURNING auth_time;

-- name: GetRefreshToken :one
SELECT * FROM auth.refresh_tokens WHERE project_number = @project_number AND token_hash = @token_hash;

-- name: DeleteRefreshToken :exec
DELETE FROM auth.refresh_tokens WHERE project_number = @project_number AND token_hash = @token_hash;

-- name: PurgeEndedRefreshTokens :execrows
-- scope: global — housekeeping across projects: one batch of the tokens that stopped working 30
-- days ago (ended_at: their user deleted, or their session revoked; migration auth 00004). Until
-- then a refresh with one answers USER_NOT_FOUND or TOKEN_EXPIRED, which sign the client out.
-- A live token has no ended_at and is never purged: refresh tokens do not expire (ADR-004).
DELETE FROM auth.refresh_tokens
WHERE token_hash IN (
    SELECT r.token_hash FROM auth.refresh_tokens r
    WHERE r.ended_at < now() - interval '30 days'
    ORDER BY r.ended_at
    LIMIT sqlc.arg(batch)::int);

-- name: TouchRefreshToken :exec
UPDATE auth.refresh_tokens SET last_used_at = now() WHERE project_number = @project_number AND token_hash = @token_hash;

-- name: InsertSigningKey :one
INSERT INTO auth.signing_keys (kid, project_number, purpose, state, private_key_enc, public_jwk, activated_at)
VALUES (@kid, @project_number, @purpose, @state, @private_key_enc, @public_jwk, sqlc.narg(activated_at))
RETURNING *;

-- name: ListSigningKeys :many
SELECT * FROM auth.signing_keys
WHERE project_number = @project_number AND purpose = @purpose AND state <> 'destroyed'
ORDER BY created_at;

-- name: SetSigningKeyState :exec
UPDATE auth.signing_keys SET
    state = @state,
    activated_at = CASE WHEN @state = 'active' THEN now() ELSE activated_at END,
    retired_at = CASE WHEN @state = 'retired' THEN now() ELSE retired_at END,
    private_key_enc = CASE WHEN @state = 'destroyed' THEN NULL ELSE private_key_enc END
WHERE project_number = @project_number AND kid = @kid;

-- name: ListSealedKeys :many
-- scope: global — the start-up check of the master key: a page of the private keys stored,
-- after the last one a page returned.
SELECT kid, private_key_enc FROM auth.signing_keys
WHERE private_key_enc IS NOT NULL AND kid > @after::text
ORDER BY kid
LIMIT @page_size;

-- name: ListRotationDue :many
-- scope: global — the rotation job walks every project's active keys.
SELECT project_number, purpose, kid, activated_at FROM auth.signing_keys
WHERE state = 'active' AND activated_at < @before;

-- name: ListRetiredToDestroy :many
-- scope: global — the rotation job destroys retired keys whose tokens have all expired.
SELECT project_number, kid FROM auth.signing_keys
WHERE state = 'retired' AND retired_at < @before AND purpose = @purpose;

-- name: PurgeAuthAudit :execrows
-- scope: global — housekeeping across projects: one batch of the sign-in audit rows older than
-- @days days, oldest first. The age is the database's clock, which also dated the rows.
DELETE FROM auth.audit
WHERE id IN (
    SELECT a.id FROM auth.audit a
    WHERE a.at < now() - make_interval(days => sqlc.arg(days)::int)
    ORDER BY a.at
    LIMIT sqlc.arg(batch)::int);

-- name: InsertAuthAudit :exec
INSERT INTO auth.audit (project_number, tenant_id, uid, event, result, ip, details)
VALUES (@project_number, @tenant_id, sqlc.narg(uid), @event, @result, sqlc.narg(ip), @details);
