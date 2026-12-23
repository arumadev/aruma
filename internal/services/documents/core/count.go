package core

import (
	"bytes"
	"context"
	"crypto/sha256"
	"math"
	"time"

	"github.com/arumadev/aruma/internal/services/documents/queries"
)

// Counting without documents: what a count() needs of a query without a filter, or of one a range
// of an index answers whole, is how many index entries there are, and Postgres counts them
// without reading a document (queries.CountCollection, CountIndexEntries). A count is one
// snapshot, read countPage entries at a time so that no statement grows with the collection past
// the pool's bound on one (store.Timeout).

// countPage is how many entries a statement of a count reads at most (a variable for tests).
var countPage = 200_000

// CountRequest is a count of the documents of a scope: a collection, or with AllDescendants the
// collections of one id below Parent.
type CountRequest struct {
	Parent         Path
	CollectionID   string
	AllDescendants bool
	// Limit stops the count there; 0 counts every document.
	Limit int64
	ReadOptions
}

// Count implements Queries.
func (s *PGStore) Count(ctx context.Context, db DB, r CountRequest) (n int64, readTime time.Time, ok bool, err error) {
	if r.CollectionID == "" || r.AllDescendants && len(prefixKey(r.Parent)) >= cutLen {
		// Keys below such a parent are cut inside its prefix: only their whole names tell.
		return 0, time.Time{}, false, nil
	}
	if r.Transaction != nil {
		ref := *r.Transaction
		r.Transaction = nil
		tx, err := s.txns.use(db, ref)
		if err != nil {
			return 0, time.Time{}, false, err
		}
		if tx.mode != txnReadOnly || !r.ReadTime.IsZero() {
			return 0, time.Time{}, false, nil
		}
		n, readTime, err = atSnapshot(tx, func(t time.Time) (int64, time.Time, error) {
			r.ReadTime = t
			return s.count(ctx, db, r)
		})
		return n, readTime, err == nil, err
	}
	n, readTime, err = s.count(ctx, db, r)
	return n, readTime, err == nil, err
}

func (s *PGStore) count(ctx context.Context, db DB, r CountRequest) (int64, time.Time, error) {
	t := r.ReadTime
	if !t.IsZero() {
		// The database's window, and the commit that may be between its stamp and COMMIT: once
		// it is waited for, the snapshot that follows holds every commit up to t.
		if _, err := s.snapshot(ctx, db, t); err != nil {
			return 0, time.Time{}, err
		}
	}
	rd, err := s.BeginIndexRead(ctx, db)
	if err != nil {
		return 0, time.Time{}, err
	}
	defer rd.Close(ctx)
	limit := r.Limit
	if limit <= 0 {
		limit = math.MaxInt64
	}
	docs, versions := rd.countScope(r)
	n, err := countPages(ctx, docs, limit)
	if err != nil {
		return 0, time.Time{}, err
	}
	if t.IsZero() {
		return n, rd.ReadTime(), nil
	}
	// A document that changed since t is not among them, and the image it had at t is a version:
	// in one snapshot each is counted once.
	v, err := countPages(ctx, versions, limit-n)
	if err != nil {
		return 0, time.Time{}, err
	}
	return n + v, t, nil
}

// pageCount counts up to limit entries from stored key lo on (nil: from the first), and returns
// the last one's key.
type pageCount func(ctx context.Context, lo []byte, limit int32) (n int64, last []byte, err error)

// countPages counts up to limit entries, a page at a time.
func countPages(ctx context.Context, page pageCount, limit int64) (int64, error) {
	var total int64
	var lo []byte
	for total < limit {
		want := min(limit-total, int64(countPage))
		n, last, err := page(ctx, lo, int32(want))
		if err != nil {
			return 0, err
		}
		total += n
		if n < want {
			break
		}
		lo = append(bytes.Clone(last), 0x00) // no stored key is a prefix of another in its scope
	}
	return total, nil
}

// countScope returns the counts of r's documents (at r.ReadTime those unchanged since) and of
// the versions that stood for the others at r.ReadTime.
func (r *IndexRead) countScope(c CountRequest) (docs, versions pageCount) {
	p, d, t := r.db.Project, r.db.ID, c.ReadTime
	if !c.AllDescendants {
		h := sha256.Sum256(collectionPrefix(c.Parent, c.CollectionID))
		from := func(lo []byte) []byte {
			if lo == nil {
				return []byte{}
			}
			return lo
		}
		versions = func(ctx context.Context, lo []byte, limit int32) (int64, []byte, error) {
			x, err := r.q.CountCollectionVersionsAt(ctx, queries.CountCollectionVersionsAtParams{ProjectNumber: p, DatabaseID: d,
				ParentHash: h[:], Lo: from(lo), ReadTime: t, RowLimit: limit})
			return x.N, x.Last, err
		}
		if !t.IsZero() {
			return func(ctx context.Context, lo []byte, limit int32) (int64, []byte, error) {
				x, err := r.q.CountCollectionAt(ctx, queries.CountCollectionAtParams{ProjectNumber: p, DatabaseID: d,
					ParentHash: h[:], Lo: from(lo), ReadTime: t, RowLimit: limit})
				return x.N, x.Last, err
			}, versions
		}
		return func(ctx context.Context, lo []byte, limit int32) (int64, []byte, error) {
			x, err := r.q.CountCollection(ctx, queries.CountCollectionParams{ProjectNumber: p, DatabaseID: d,
				ParentHash: h[:], Lo: from(lo), RowLimit: limit})
			return x.N, x.Last, err
		}, versions
	}
	h := sha256.Sum256([]byte(c.CollectionID))
	// Everything below the parent, as descendants bounds it: the parent's prefix is shorter than
	// a cut key, so the bounds are exact.
	prefix := prefixKey(c.Parent)
	first, hi := append(bytes.Clone(prefix), segNumeric), append(bytes.Clone(prefix), pastChildren)
	from := func(lo []byte) []byte {
		if lo == nil {
			return first
		}
		return lo
	}
	versions = func(ctx context.Context, lo []byte, limit int32) (int64, []byte, error) {
		x, err := r.q.CountGroupVersionsAt(ctx, queries.CountGroupVersionsAtParams{ProjectNumber: p, DatabaseID: d,
			CgHash: h[:], Lo: from(lo), Hi: hi, ReadTime: t, RowLimit: limit})
		return x.N, x.Last, err
	}
	if !t.IsZero() {
		return func(ctx context.Context, lo []byte, limit int32) (int64, []byte, error) {
			x, err := r.q.CountGroupAt(ctx, queries.CountGroupAtParams{ProjectNumber: p, DatabaseID: d,
				CgHash: h[:], Lo: from(lo), Hi: hi, ReadTime: t, RowLimit: limit})
			return x.N, x.Last, err
		}, versions
	}
	return func(ctx context.Context, lo []byte, limit int32) (int64, []byte, error) {
		x, err := r.q.CountGroup(ctx, queries.CountGroupParams{ProjectNumber: p, DatabaseID: d,
			CgHash: h[:], Lo: from(lo), Hi: hi, RowLimit: limit})
		return x.N, x.Last, err
	}, versions
}

// Count returns how many entries of an index r's bounds hold, up to limit, without reading their
// rows. ok is false when the bounds do not decide it by the stored keys: one longer than a stored
// key keeps, whose entries only their whole keys tell apart.
func (r *IndexRead) Count(ctx context.Context, ir IndexRange, limit int64) (n int64, ok bool, err error) {
	if len(ir.Lo) > cutLen || len(ir.Hi) > cutLen {
		return 0, false, nil
	}
	if !r.ready(ir.Index) {
		return 0, false, errIndexNotReady
	}
	first, hi := ir.bounds()
	n, err = countPages(ctx, func(ctx context.Context, lo []byte, limit int32) (int64, []byte, error) {
		if lo == nil {
			lo = first
		}
		x, err := r.q.CountIndexEntries(ctx, queries.CountIndexEntriesParams{ProjectNumber: r.db.Project, DatabaseID: r.db.ID,
			IndexID: ir.Index, Lo: lo, Hi: hi, RowLimit: limit})
		return x.N, x.Last, err
	}, limit)
	return n, err == nil, err
}
