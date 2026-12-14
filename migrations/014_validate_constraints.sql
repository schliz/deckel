-- +goose Up

-- Migration 007 added its range checks as NOT VALID so that an upgrade can
-- never fail on historic rows (e.g. a deposit booked through the old float
-- parser with "inf"). New rows are checked either way; this migration also
-- validates the existing rows wherever they already comply. A constraint
-- whose old data still violates it stays NOT VALID and is reported as a
-- WARNING in the startup log; docs/UPGRADING.md lists the queries to find and
-- correct those rows, after which the next startup (or a manual
-- `ALTER TABLE … VALIDATE CONSTRAINT …`) validates it.

-- +goose StatementBegin
DO $$
DECLARE
    c record;
BEGIN
    FOR c IN
        SELECT con.conname, rel.relname
        FROM pg_constraint con
        JOIN pg_class rel ON rel.oid = con.conrelid
        JOIN pg_namespace nsp ON nsp.oid = rel.relnamespace
        WHERE con.contype = 'c'
          AND NOT con.convalidated
          AND nsp.nspname = current_schema()
          AND rel.relname IN ('transactions', 'items', 'settings')
    LOOP
        BEGIN
            EXECUTE format('ALTER TABLE %I VALIDATE CONSTRAINT %I', c.relname, c.conname);
        EXCEPTION WHEN check_violation THEN
            RAISE WARNING 'constraint %.% left NOT VALID: existing rows violate it (see docs/UPGRADING.md)',
                c.relname, c.conname;
        END;
    END LOOP;
END;
$$;
-- +goose StatementEnd

-- +goose Down

-- Validation cannot be undone and is harmless to keep; nothing to revert.
SELECT 1;
