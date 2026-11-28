-- holds_advisory_lock: true when this session holds the two-int advisory lock (ns, key).
-- The claim query uses it as a guard (D-08, lock loss, option C). sqlc does not know the pg_locks view.
-- A migration on main never changes. Add a new file.

-- +goose Up
-- +goose StatementBegin
CREATE FUNCTION holds_advisory_lock(ns oid, key oid) RETURNS boolean
LANGUAGE sql VOLATILE AS $$
  SELECT EXISTS (
    SELECT 1 FROM pg_locks
    WHERE locktype = 'advisory'
      AND classid = ns
      AND objid = key
      AND objsubid = 2
      AND pid = pg_backend_pid()
      AND granted)
$$;
-- +goose StatementEnd

-- +goose Down
DROP FUNCTION holds_advisory_lock(oid, oid);
