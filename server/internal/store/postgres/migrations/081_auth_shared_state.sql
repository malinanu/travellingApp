-- Login attempt counters and OAuth exchange codes, shared by every API
-- instance. Before this they lived in each process's memory, so a second
-- instance (or a restart) reset brute-force counters and a code minted by one
-- instance could not be redeemed on another.

-- key_hash is a SHA-256 of limiter name + "ip:email"/"ip:user" so raw emails
-- and IPs are not stored.
CREATE TABLE IF NOT EXISTS auth_attempts (
    key_hash TEXT PRIMARY KEY,
    count    INTEGER NOT NULL,
    reset_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX IF NOT EXISTS auth_attempts_reset_at_idx ON auth_attempts (reset_at);

-- payload is the login response sealed with AES-GCM under a key derived from
-- the code itself, so a database read alone cannot recover a session token.
-- code_hash is a separate derivation of the same code.
CREATE TABLE IF NOT EXISTS auth_exchange_codes (
    code_hash  TEXT PRIMARY KEY,
    payload    BYTEA NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX IF NOT EXISTS auth_exchange_codes_expires_at_idx ON auth_exchange_codes (expires_at);
