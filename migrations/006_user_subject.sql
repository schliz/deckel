-- +goose Up
ALTER TABLE users ADD COLUMN subject TEXT;
CREATE UNIQUE INDEX users_subject_key ON users (subject) WHERE subject IS NOT NULL;

-- +goose Down
DROP INDEX IF EXISTS users_subject_key;
ALTER TABLE users DROP COLUMN IF EXISTS subject;
