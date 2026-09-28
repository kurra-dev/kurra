-- Nullable: existing/admin-minted tokens are unaffected (NULL = never
-- expires, today's behavior, unchanged). Only auth.TokenExpirer's
-- CreateTokenWithExpiry sets it. See internal/auth.TokenExpirer.
ALTER TABLE api_tokens
    ADD COLUMN expires_at timestamptz;
