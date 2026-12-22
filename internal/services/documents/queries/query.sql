-- The reference path's scans (ADR-025 §1): the documents below a parent, of every collection
-- (a kindless all-descendants query) or of one collection id (a collection group query), in
-- name key order, at the latest or at a read_time as documents.sql's reads are. lo and hi
-- bound the stored name_key, after the whole name; core orders rows that share a cut prefix by
-- name and drops those outside the parent by the whole name. How the pages are written, and why,
-- is in documents.sql.

-- name: ScanRange :many
SELECT s.seq, s.last_ts, x.name, x.doc, x.create_time, x.update_time
FROM documents.sequencer s
LEFT JOIN LATERAL (
    SELECT d.name_key, d.name, d.doc, d.create_time, d.update_time
    FROM documents.documents d
    WHERE d.project_number = s.project_number AND d.database_id = s.database_id
        AND d.name_key >= @lo AND d.name_key < @hi AND d.name > @after
    ORDER BY d.name_key
    LIMIT @row_limit
) x ON true
WHERE s.project_number = @project_number AND s.database_id = @database_id
ORDER BY x.name_key;

-- name: ScanRangeAt :many
SELECT s.seq, s.last_ts, (now() - b.version_retention)::timestamptz AS earliest,
    x.name, x.doc, x.create_time, x.update_time
FROM documents.sequencer s
JOIN documents.databases b ON b.project_number = s.project_number AND b.database_id = s.database_id
LEFT JOIN LATERAL (
    SELECT y.name_key, y.name, y.doc, y.create_time, y.update_time FROM (
        (SELECT d.name_key, d.name, d.doc, d.create_time, d.update_time
         FROM documents.documents d
         WHERE d.project_number = s.project_number AND d.database_id = s.database_id
             AND d.name_key >= @lo AND d.name_key < @hi AND d.name > @after
             AND d.update_time <= @read_time::timestamptz
         ORDER BY d.name_key
         LIMIT @row_limit)
        UNION ALL
        (SELECT v.name_key, v.name, v.doc, v.create_time, v.begin_time
         FROM documents.versions v
         WHERE v.project_number = s.project_number AND v.database_id = s.database_id
             AND v.name_key >= @lo AND v.name_key < @hi AND v.name > @after
             AND v.begin_time <= @read_time::timestamptz AND v.end_time > @read_time::timestamptz
         ORDER BY v.name_key
         LIMIT @row_limit)
    ) y
    ORDER BY y.name_key
    LIMIT @row_limit
) x ON true
WHERE s.project_number = @project_number AND s.database_id = @database_id
ORDER BY x.name_key;

-- name: ScanGroup :many
SELECT s.seq, s.last_ts, x.name, x.doc, x.create_time, x.update_time
FROM documents.sequencer s
LEFT JOIN LATERAL (
    SELECT d.name_key, d.name, d.doc, d.create_time, d.update_time
    FROM documents.documents d
    WHERE d.project_number = s.project_number AND d.database_id = s.database_id
        AND (d.cg_hash, d.name_key) >= (@cg_hash::bytea, @lo::bytea)
        AND (d.cg_hash, d.name_key) < (@cg_hash::bytea, @hi::bytea)
        AND d.collection_id = @collection_id AND d.name > @after
    ORDER BY d.cg_hash, d.name_key
    LIMIT @row_limit
) x ON true
WHERE s.project_number = @project_number AND s.database_id = @database_id
ORDER BY x.name_key;

-- name: ScanGroupAt :many
SELECT s.seq, s.last_ts, (now() - b.version_retention)::timestamptz AS earliest,
    x.name, x.doc, x.create_time, x.update_time
FROM documents.sequencer s
JOIN documents.databases b ON b.project_number = s.project_number AND b.database_id = s.database_id
LEFT JOIN LATERAL (
    SELECT y.name_key, y.name, y.doc, y.create_time, y.update_time FROM (
        (SELECT d.name_key, d.name, d.doc, d.create_time, d.update_time
         FROM documents.documents d
         WHERE d.project_number = s.project_number AND d.database_id = s.database_id
             AND (d.cg_hash, d.name_key) >= (@cg_hash::bytea, @lo::bytea)
             AND (d.cg_hash, d.name_key) < (@cg_hash::bytea, @hi::bytea)
             AND d.collection_id = @collection_id AND d.name > @after AND d.update_time <= @read_time::timestamptz
         ORDER BY d.cg_hash, d.name_key
         LIMIT @row_limit)
        UNION ALL
        (SELECT v.name_key, v.name, v.doc, v.create_time, v.begin_time
         FROM documents.versions v
         WHERE v.project_number = s.project_number AND v.database_id = s.database_id
             AND (v.cg_hash, v.name_key) >= (@cg_hash::bytea, @lo::bytea)
             AND (v.cg_hash, v.name_key) < (@cg_hash::bytea, @hi::bytea)
             AND v.collection_id = @collection_id AND v.name > @after
             AND v.begin_time <= @read_time::timestamptz AND v.end_time > @read_time::timestamptz
         ORDER BY v.cg_hash, v.name_key
         LIMIT @row_limit)
    ) y
    ORDER BY y.name_key
    LIMIT @row_limit
) x ON true
WHERE s.project_number = @project_number AND s.database_id = @database_id
ORDER BY x.name_key;

-- The counts of a query without a filter (core/count.go): a page of a scope's names is counted
-- from the scope's index alone, with no document read, so that where the visibility map has a
-- table's pages (after a vacuum) the table is not read either. The rows are therefore matched on
-- the SHA-256 of the scope alone, and not again on parent and collection_id, which the index does
-- not hold. last is the page's last name_key, NULL when it is empty: the next page starts past
-- it. A caller at a read_time counts both tables in one snapshot.

-- name: CountCollection :one
SELECT count(*) AS n, max(x.name_key)::bytea AS last FROM (
    SELECT d.name_key FROM documents.documents d
    WHERE d.project_number = @project_number AND d.database_id = @database_id
        AND (d.parent_hash, d.name_key) >= (@parent_hash::bytea, @lo::bytea) AND d.parent_hash <= @parent_hash::bytea
    ORDER BY d.parent_hash, d.name_key
    LIMIT @row_limit
) x;

-- name: CountCollectionAt :one
SELECT count(*) AS n, max(x.name_key)::bytea AS last FROM (
    SELECT d.name_key FROM documents.documents d
    WHERE d.project_number = @project_number AND d.database_id = @database_id
        AND (d.parent_hash, d.name_key) >= (@parent_hash::bytea, @lo::bytea) AND d.parent_hash <= @parent_hash::bytea
        AND d.update_time <= @read_time::timestamptz
    ORDER BY d.parent_hash, d.name_key
    LIMIT @row_limit
) x;

-- name: CountCollectionVersionsAt :one
SELECT count(*) AS n, max(x.name_key)::bytea AS last FROM (
    SELECT v.name_key FROM documents.versions v
    WHERE v.project_number = @project_number AND v.database_id = @database_id
        AND (v.parent_hash, v.name_key) >= (@parent_hash::bytea, @lo::bytea) AND v.parent_hash <= @parent_hash::bytea
        AND v.begin_time <= @read_time::timestamptz AND v.end_time > @read_time::timestamptz
    ORDER BY v.parent_hash, v.name_key
    LIMIT @row_limit
) x;

-- name: CountGroup :one
SELECT count(*) AS n, max(x.name_key)::bytea AS last FROM (
    SELECT d.name_key FROM documents.documents d
    WHERE d.project_number = @project_number AND d.database_id = @database_id
        AND (d.cg_hash, d.name_key) >= (@cg_hash::bytea, @lo::bytea)
        AND (d.cg_hash, d.name_key) < (@cg_hash::bytea, @hi::bytea)
    ORDER BY d.cg_hash, d.name_key
    LIMIT @row_limit
) x;

-- name: CountGroupAt :one
SELECT count(*) AS n, max(x.name_key)::bytea AS last FROM (
    SELECT d.name_key FROM documents.documents d
    WHERE d.project_number = @project_number AND d.database_id = @database_id
        AND (d.cg_hash, d.name_key) >= (@cg_hash::bytea, @lo::bytea)
        AND (d.cg_hash, d.name_key) < (@cg_hash::bytea, @hi::bytea)
        AND d.update_time <= @read_time::timestamptz
    ORDER BY d.cg_hash, d.name_key
    LIMIT @row_limit
) x;

-- name: CountGroupVersionsAt :one
SELECT count(*) AS n, max(x.name_key)::bytea AS last FROM (
    SELECT v.name_key FROM documents.versions v
    WHERE v.project_number = @project_number AND v.database_id = @database_id
        AND (v.cg_hash, v.name_key) >= (@cg_hash::bytea, @lo::bytea)
        AND (v.cg_hash, v.name_key) < (@cg_hash::bytea, @hi::bytea)
        AND v.begin_time <= @read_time::timestamptz AND v.end_time > @read_time::timestamptz
    ORDER BY v.cg_hash, v.name_key
    LIMIT @row_limit
) x;
