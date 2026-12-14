-- Existing identities retain their UUID and have no login password.
ALTER TABLE users ADD COLUMN password_hash bytea;
CREATE INDEX users_legacy_email ON users (lower(email)) WHERE password_hash IS NULL;
