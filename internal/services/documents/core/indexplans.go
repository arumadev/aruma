package core

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/arumadev/aruma/internal/services/documents/queries"
)

// indexPlans are the planner settings of the statements a request runs on documents and index
// entries: each has an index that serves it, and must use it whatever Postgres knows of the
// tables. A session keeps the generic plan it made of a prepared statement until the table is
// analyzed again. Made while a project held a handful of documents, that plan is a sequential
// scan, the cheaper one of a table of a page; once the project imports 100,000 documents, every
// lookup by name of every query scans them all, for a minute or more, until autovacuum analyzes
// the tables. A database without any statistics is planned alike, with a bitmap of all its
// documents. The statements' own shape keeps the planner to the right index (documents.sql,
// indexes.sql); the first two settings keep it to an index. They discourage a plan and forbid
// none. The third keeps the plan: with one plan worth having, planning a page again for its own
// values, which Postgres does where they make the estimate lower, costs as much as reading it.
var indexPlans = []struct{ name, value string }{
	{"enable_seqscan", "off"},
	{"enable_bitmapscan", "off"},
	{"plan_cache_mode", "force_generic_plan"},
}

// indexPlansLocal sets indexPlans until the transaction ends, a statement each.
func indexPlansLocal() []string {
	out := make([]string, len(indexPlans))
	for i, g := range indexPlans {
		out[i] = "SET LOCAL " + g.name + " = " + g.value
	}
	return out
}

// indexReader runs single statements on the pool under indexPlans. A statement and the settings
// around it go in one round trip, as one implicit transaction: a statement that fails takes the
// settings back with it, so the connection is left as it was found either way.
type indexReader struct{ pool *pgxpool.Pool }

var _ queries.DBTX = indexReader{}

func (r indexReader) send(ctx context.Context, sql string, args []any) (pgx.BatchResults, error) {
	b := &pgx.Batch{}
	for _, g := range indexPlans {
		b.Queue("SET " + g.name + " = " + g.value)
	}
	b.Queue(sql, args...)
	for _, g := range indexPlans {
		b.Queue("RESET " + g.name)
	}
	br := r.pool.SendBatch(ctx, b)
	for range indexPlans {
		if _, err := br.Exec(); err != nil {
			_ = br.Close()
			return nil, err
		}
	}
	return br, nil
}

func (r indexReader) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	br, err := r.send(ctx, sql, args)
	if err != nil {
		return pgconn.CommandTag{}, err
	}
	tag, err := br.Exec()
	if cerr := br.Close(); err == nil {
		err = cerr
	}
	return tag, err
}

func (r indexReader) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	br, err := r.send(ctx, sql, args)
	if err != nil {
		return nil, err
	}
	rows, err := br.Query()
	if err != nil {
		_ = br.Close()
		return nil, err
	}
	return &batchRows{Rows: rows, br: br}, nil
}

func (r indexReader) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	rows, err := r.Query(ctx, sql, args...)
	return oneRow{rows, err}
}

// batchRows are the rows of indexReader's statement: closed, by the caller or past the last row,
// they end the batch and give its connection back.
type batchRows struct {
	pgx.Rows
	br     pgx.BatchResults
	closed bool
	err    error
}

func (r *batchRows) Next() bool {
	if r.Rows.Next() {
		return true
	}
	r.Close()
	return false
}

func (r *batchRows) Close() {
	if r.closed {
		return
	}
	r.closed = true
	r.Rows.Close()
	r.err = r.br.Close()
}

func (r *batchRows) Err() error {
	if err := r.Rows.Err(); err != nil {
		return err
	}
	return r.err
}

type oneRow struct {
	rows pgx.Rows
	err  error
}

func (r oneRow) Scan(dest ...any) error {
	if r.err != nil {
		return r.err
	}
	defer r.rows.Close()
	if !r.rows.Next() {
		if err := r.rows.Err(); err != nil {
			return err
		}
		return pgx.ErrNoRows
	}
	if err := r.rows.Scan(dest...); err != nil {
		return err
	}
	r.rows.Close()
	return r.rows.Err()
}
