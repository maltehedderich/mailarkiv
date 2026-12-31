-- How a source signs in: with a password, or with OAuth at the provider named
-- here, such as google. collect checks the name. With OAuth, sealed_password
-- holds the sealed refresh token in place of a password.
ALTER TABLE imap_source ADD COLUMN sign_in TEXT NOT NULL DEFAULT 'password';

-- Identifies the account at the OAuth provider, whose address can change. NULL
-- for a password, and once the source is removed.
ALTER TABLE imap_source ADD COLUMN oauth_subject TEXT
    CHECK ((oauth_subject IS NOT NULL) = (sign_in <> 'password' AND removed_at IS NULL));

-- The client that signs in to every mailbox of an OAuth provider.
CREATE TABLE oauth_client (
    -- As in imap_source.sign_in.
    provider      TEXT PRIMARY KEY,
    client_id     TEXT NOT NULL,
    -- AES-256-GCM output under the key file, like imap_source.sealed_password.
    sealed_secret BLOB NOT NULL
) STRICT;
