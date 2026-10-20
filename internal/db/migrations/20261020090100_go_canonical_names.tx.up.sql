SET statement_timeout = 0;

-- A Go module is named by its module path and version ("github.com/Azure/x",
-- "v1.0.0-RC1"), not by the GOPROXY wire encoding of either
-- ("github.com/!azure/x", "v1.0.0-!r!c1"). Rows written under the wire
-- spelling are rewritten to the real one.

-- The module path or version a GOPROXY-escaped string stands for. A string
-- that is not a valid escaping is returned as it is.
CREATE OR REPLACE FUNCTION pg_temp.go_unescape(s text) RETURNS text
LANGUAGE plpgsql IMMUTABLE AS $$
DECLARE r text := s;
BEGIN
    IF s IS NULL OR strpos(s, '!') = 0 THEN
        RETURN s;
    END IF;
    IF s ~ '[^ -~]' OR s !~ '^([^!A-Z]|![a-z])*$' THEN
        RETURN s;
    END IF;
    FOR c IN 97..122 LOOP
        r := replace(r, '!' || chr(c), chr(c - 32));
    END LOOP;
    RETURN r;
END
$$;

-- A mirror's catalog rows. storage_key is unchanged: objects are not renamed.
UPDATE cached_artifacts
   SET name = pg_temp.go_unescape(name), version = pg_temp.go_unescape(version)
 WHERE ecosystem IN ('go', 'go-published')
   AND (name LIKE '%!%' OR version LIKE '%!%');

-- blocked_artifacts is unique on (tenant, ecosystem, name, version, path,
-- gate): drop an escaped row whose rewritten twin exists, then rewrite the rest.
DELETE FROM blocked_artifacts e USING blocked_artifacts c
 WHERE e.ecosystem = 'go' AND c.ecosystem = 'go' AND e.tenant_id = c.tenant_id
   AND e.path = c.path AND e.gate = c.gate AND e.id <> c.id
   AND (e.name LIKE '%!%' OR e.version LIKE '%!%')
   AND c.name = pg_temp.go_unescape(e.name) AND c.version = pg_temp.go_unescape(e.version);
-- Two rows that both need rewriting and rewrite to the same key: keep one.
DELETE FROM blocked_artifacts e USING blocked_artifacts c
 WHERE e.ecosystem = 'go' AND c.ecosystem = 'go' AND e.tenant_id = c.tenant_id
   AND e.path = c.path AND e.gate = c.gate AND e.id > c.id
   AND (e.name LIKE '%!%' OR e.version LIKE '%!%') AND (c.name LIKE '%!%' OR c.version LIKE '%!%')
   AND pg_temp.go_unescape(c.name) = pg_temp.go_unescape(e.name)
   AND pg_temp.go_unescape(c.version) = pg_temp.go_unescape(e.version);
UPDATE blocked_artifacts
   SET name = pg_temp.go_unescape(name), version = pg_temp.go_unescape(version)
 WHERE ecosystem = 'go' AND (name LIKE '%!%' OR version LIKE '%!%');

DROP FUNCTION pg_temp.go_unescape(text);
