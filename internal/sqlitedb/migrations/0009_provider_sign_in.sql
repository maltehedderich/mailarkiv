-- 1 when the operator disabled the account. It then starts no session.
ALTER TABLE account ADD COLUMN disabled INTEGER NOT NULL DEFAULT 0 CHECK (disabled IN (0, 1));

-- NULL when the account has no password. No password then signs in to it.
ALTER TABLE account ALTER COLUMN password_hash DROP NOT NULL;

-- The provider identity an account signs in with. One per account, and an
-- identity opens one account.
CREATE TABLE account_link (
    account_id INTEGER PRIMARY KEY REFERENCES account (id),
    issuer     TEXT NOT NULL,
    subject    TEXT NOT NULL,
    UNIQUE (issuer, subject)
) STRICT;
