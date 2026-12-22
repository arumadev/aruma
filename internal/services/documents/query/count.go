package query

import (
	"bytes"
	"math"
	"slices"

	"github.com/arumadev/aruma/internal/services/documents/index"
	"github.com/arumadev/aruma/internal/services/documents/value"
)

// Counts without documents: a query's count() is the number of index entries that stand for its
// results when each result has one entry and each entry a result. CountsScope and
// Plan.CountsEntries say when; any other count reads the documents, as every other aggregation
// does.

// CountsScope reports whether q's results, before its offset and limit, are every document of its
// collection or collection group: it has no filter and no cursor, and orders by __name__ alone,
// which every document has.
func (q *Query) CountsScope() bool {
	return q.CollectionID != "" && q.FindNearest == nil && q.Limit != 0 && q.Where == nil && q.Start == nil && q.End == nil &&
		len(q.Order) == 1 && q.Order[0].Path.IsDocumentID()
}

// CountsEntries reports whether the results of q, which p plans, before its offset and limit, are
// exactly the documents of the entries of p's scans, each once:
//
//   - every filter of a stream's disjunct is held by its scans' ranges, and so are q's cursors,
//     so nothing is left to the runner;
//   - no document is in two streams: any two hold a field to different values. The members of an
//     in are such, those of an array-contains-any are not.
//
// A stream of one scan has one entry a document: an index has one for a document, or for an
// element of its array one for each distinct one, of which the scan holds one. A stream that
// intersects several has one name for a document.
func (p *Plan) CountsEntries(q *Query) bool {
	for i := range p.Streams {
		st := &p.Streams[i]
		for j := range st.Scans {
			if !st.Scans[j].Cursors {
				return false
			}
		}
		for _, l := range st.Conjunction {
			if !slices.ContainsFunc(st.Scans, func(s Scan) bool { return slices.Contains(s.Exact, l) || slices.Contains(s.Names, l) }) {
				return false
			}
		}
		for j := range i {
			if !disjoint(&p.Streams[j], st) {
				return false
			}
		}
	}
	return true
}

// disjoint reports whether no document is in both streams: one field is held to a value by each,
// and the values differ.
func disjoint(a, b *Stream) bool {
	for _, l := range a.Conjunction {
		k, ok := heldKey(l)
		if !ok {
			continue
		}
		for _, m := range b.Conjunction {
			if n, ok := heldKey(m); ok && slices.Equal(l.Path, m.Path) && !bytes.Equal(k, n) {
				return true
			}
		}
	}
	return false
}

// heldKey is the sort key of the one value a filter holds its field to; ok is false for a filter
// that holds it to none.
func heldKey(f *Filter) (k []byte, ok bool) {
	switch f.Op {
	case index.OpEqual:
		return value.Key(f.Value), true
	case index.OpIsNull:
		return value.Key(value.Null()), true
	case index.OpIsNaN:
		return value.Key(value.Double(math.NaN())), true
	}
	return nil, false
}

// CountsOnly reports whether every aggregation is a count, and how many results decide them all:
// the most any up_to asks for, or -1 for every result.
func CountsOnly(aggs []Aggregation) (upTo int64, ok bool) {
	for _, a := range aggs {
		switch {
		case a.Op != index.AggCount:
			return 0, false
		case !a.Bounded:
			upTo = -1
		case upTo >= 0:
			upTo = max(upTo, a.UpTo)
		}
	}
	return upTo, len(aggs) > 0
}

// AddCount accumulates n results at once, where every aggregation is a count (CountsOnly).
func (a *Aggregator) AddCount(n int64) {
	for i, agg := range a.aggs {
		if acc := &a.acc[i]; agg.Bounded {
			acc.n = min(acc.n+n, agg.UpTo)
		} else {
			acc.n += n
		}
	}
}
