package api

import (
	"context"
	"time"

	"github.com/arumadev/aruma/internal/services/documents/core"
	"github.com/arumadev/aruma/internal/services/documents/query"
	"github.com/arumadev/aruma/internal/services/documents/wire"
)

// countResults counts q's results without reading a document, up to upTo of them (-1: all), when
// index entries alone decide the count (package query, count.go): the names of a collection or a
// collection group for a query without a filter, at the latest commit, at a read_time and in a
// read-only transaction; the entries of the indexes q is planned on for one they answer whole,
// at the latest commit. It answers what runQuery would, at one commit. ok is false for any other
// query, which runQuery then serves; nothing was read for it.
//
// The entries are not checked against their documents, as an index path's candidates are
// (query.Recheck): that check is what a count spends its time on.
func (s *Service) countResults(ctx context.Context, a admitted, parent wire.Name, q *query.Query, ro core.ReadOptions, upTo int64) (
	n int64, readTime time.Time, ok bool, err error) {
	if s.o.ReferenceOnly || q.Limit == 0 {
		return 0, time.Time{}, false, nil
	}
	// The results past the offset the query has, and with them those the offset skips.
	want := upTo
	if q.Limit > 0 && (want < 0 || int64(q.Limit) < want) {
		want = int64(q.Limit)
	}
	most := int64(-1)
	if want >= 0 {
		// An up_to of 0 reads one result, as runQuery does.
		most = int64(q.Offset) + max(want, 1)
	}
	if q.CountsScope() {
		r := core.CountRequest{Parent: pathOf(parent), CollectionID: q.CollectionID, AllDescendants: q.AllDescendants,
			Limit: max(most, 0), ReadOptions: ro}
		if n, readTime, ok, err = s.o.Store.Count(ctx, a.db, r); err != nil {
			return 0, time.Time{}, false, s.fail(ctx, err)
		}
		if ok {
			query.Served(query.PathCount)
		}
	} else if n, readTime, ok, err = s.countEntries(ctx, a, parent, q, ro, most); err != nil {
		return 0, time.Time{}, false, s.fail(ctx, err)
	}
	if n = max(n-int64(q.Offset), 0); want >= 0 {
		n = min(n, want)
	}
	return n, readTime, ok, nil
}

// countEntries counts the entries of q's plan, up to most (-1: all), when they are q's results
// (query.Plan.CountsEntries), in one snapshot.
func (s *Service) countEntries(ctx context.Context, a admitted, parent wire.Name, q *query.Query, ro core.ReadOptions, most int64) (
	n int64, readTime time.Time, ok bool, err error) {
	if ro.Transaction != nil || !ro.ReadTime.IsZero() || q.AllDescendants && !parent.IsRoot() {
		return 0, time.Time{}, false, nil // as runIndexed
	}
	cat, err := s.o.Store.IndexCatalog(ctx, a.db)
	if err != nil {
		return 0, time.Time{}, false, err
	}
	if p, ok := q.Plan(cat); !ok || !p.CountsEntries(q) {
		return 0, time.Time{}, false, nil
	}
	rd, err := s.o.Store.BeginIndexRead(ctx, a.db)
	if err != nil {
		return 0, time.Time{}, false, err
	}
	x := &executor{s: s, rd: rd, a: a, parent: parent, q: q, page: maxPage}
	defer x.release(ctx)
	plan, ok := q.Plan(rd.Catalog())
	if !ok || !plan.CountsEntries(q) {
		return 0, time.Time{}, false, nil
	}
	u, ok := x.build(plan)
	if !ok {
		return 0, time.Time{}, false, nil
	}
	for _, r := range x.readers {
		if !r.exact {
			return 0, time.Time{}, false, nil
		}
	}
	const all = int64(1) << 62
	if most < 0 {
		most = all
	}
	for _, st := range u.streams {
		if n >= most {
			break
		}
		switch st := st.(type) {
		case *scanStream:
			if st.r.done {
				continue
			}
			c, ok, err := rd.Count(ctx, core.IndexRange{Index: st.r.id, Lo: st.r.lo, Hi: st.r.hi}, most-n)
			if err != nil || !ok {
				return 0, time.Time{}, false, err
			}
			query.EntriesRead(int(c))
			n += c
		case *mergedStream:
			for n < most {
				c, err := st.join(ctx)
				if err != nil {
					return 0, time.Time{}, false, err
				}
				if c == nil {
					break
				}
				n++
			}
		}
	}
	query.Served(plan.Path)
	return n, rd.ReadTime(), true, nil
}
