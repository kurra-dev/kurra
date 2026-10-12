SET statement_timeout = 0;

-- Redeemed OAuth authorization-code nonces, shared by every replica so a
-- single-use code is accepted once cluster-wide. Rows live only for the
-- code's TTL.
CREATE TABLE oauth_consumed_codes (
    nonce      text        PRIMARY KEY,
    expires_at timestamptz NOT NULL
);

CREATE INDEX oauth_consumed_codes_expires_at_idx ON oauth_consumed_codes (expires_at);
