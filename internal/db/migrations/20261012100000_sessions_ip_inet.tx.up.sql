SET statement_timeout = 0;

-- sessions.ip was free text with '' for "unknown". As inet, Postgres rejects a
-- malformed address and NULL means unknown. Existing rows keep their address;
-- '' and anything that does not parse become NULL rather than failing the
-- migration.
CREATE FUNCTION pg_temp.try_inet(v text) RETURNS inet
LANGUAGE plpgsql IMMUTABLE AS $$
BEGIN
    RETURN v::inet;
EXCEPTION WHEN invalid_text_representation THEN
    RETURN NULL;
END
$$;

ALTER TABLE sessions ALTER COLUMN ip DROP DEFAULT;
ALTER TABLE sessions ALTER COLUMN ip DROP NOT NULL;
ALTER TABLE sessions ALTER COLUMN ip TYPE inet USING pg_temp.try_inet(ip);

-- pg_temp outlives the transaction on a pooled connection; a rerun after a
-- rollback would otherwise find the function already there.
DROP FUNCTION pg_temp.try_inet(text);
