package core

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	"github.com/arumadev/aruma/internal/services/documents/index"
	"github.com/arumadev/aruma/internal/services/documents/value"
)

// Count is the number of documents Scan returns, of every scope, at every time, a page of a few
// entries at a time.
func TestCountIsScans(t *testing.T) {
	defer func(n int) { countPage = n }(countPage)
	countPage = 3
	s, _ := newStore(t, Options{})
	ctx := t.Context()
	long := strings.Repeat("x", 1400)
	parents := []Path{nil, ParsePath("c/1"), ParsePath("c/" + long + "a"), ParsePath("c/" + long + "a/g/" + long + "b")}
	r := rand.New(rand.NewPCG(1, 2))
	id := func() string {
		if r.IntN(6) == 0 {
			return fmt.Sprintf("%s%c", long, 'a'+rune(r.IntN(3)))
		}
		if r.IntN(3) == 0 {
			return fmt.Sprintf("__id%d__", r.IntN(9))
		}
		return fmt.Sprint(r.IntN(12))
	}
	var times []time.Time
	for range 40 {
		seen := map[string]bool{}
		var ws []Write
		for range 8 {
			parent := parents[r.IntN(len(parents))]
			p := append(append(Path{}, parent...), []string{"c", "g", "cc"}[r.IntN(3)], id())
			if seen[p.String()] {
				continue
			}
			seen[p.String()] = true
			fields := doc()
			if len(p.String()) < 2500 { // past it a field's entry is too large
				fields = doc("a", value.Int(r.Int64N(100)))
			}
			if r.IntN(4) == 0 {
				ws = append(ws, Write{Kind: WriteDelete, Path: p})
			} else {
				ws = append(ws, set(p.String(), fields))
			}
		}
		times = append(times, mustCommit(t, s, ws...).CommitTime)
	}
	counted, scanned := 0, 0
	for range 600 {
		scan := ScanRequest{Parent: parents[r.IntN(len(parents))], CollectionID: []string{"c", "g", "cc", "none"}[r.IntN(4)],
			AllDescendants: r.IntN(2) == 0, PageSize: MaxPageSize}
		if r.IntN(2) == 0 {
			scan.ReadTime = times[r.IntN(len(times))]
		}
		limit := int64(r.IntN(3) * r.IntN(20))
		n, at, ok, err := s.Count(ctx, testDB, CountRequest{Parent: scan.Parent, CollectionID: scan.CollectionID,
			AllDescendants: scan.AllDescendants, Limit: limit, ReadOptions: scan.ReadOptions})
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			scanned++
			continue
		}
		counted++
		res, err := s.Scan(ctx, testDB, scan)
		if err != nil {
			t.Fatal(err)
		}
		want := int64(len(res.Documents))
		if limit > 0 {
			want = min(want, limit)
		}
		if n != want || !at.Equal(res.ReadTime) {
			t.Fatalf("%+v limit %d: %d at %v, a scan %d at %v", scan, limit, n, at, want, res.ReadTime)
		}
	}
	if counted < 400 || scanned == 0 {
		t.Errorf("%d counted, %d left to a scan", counted, scanned)
	}

	// The window of read times is Scan's.
	for _, at := range []time.Time{time.Now().Add(-2 * time.Hour).Truncate(time.Microsecond), time.Now().Add(time.Hour).Truncate(time.Microsecond)} {
		o := ReadOptions{ReadTime: at}
		_, _, _, err := s.Count(ctx, testDB, CountRequest{CollectionID: "c", ReadOptions: o})
		_, scanErr := s.Scan(ctx, testDB, ScanRequest{CollectionID: "c", ReadOptions: o})
		if err == nil || !errors.Is(err, scanErr) {
			t.Errorf("at %v: %v, a scan %v", at, err, scanErr)
		}
	}
}

// A read-only transaction whose first read is a count reads everything after it at the count's
// commit; a read-write one leaves counting to Scan, which records what it read.
func TestCountInTransactions(t *testing.T) {
	s, _ := newStore(t, Options{})
	ctx := t.Context()
	mustCommit(t, s, set("c/1", doc()), set("c/2", doc()))
	ro := begin(t, s, Principal{Admin: true}, TransactionOptions{ReadOnly: true})
	count := func(ref TransactionRef) (int64, bool) {
		n, _, ok, err := s.Count(ctx, testDB, CountRequest{CollectionID: "c", ReadOptions: in(ref)})
		if err != nil {
			t.Fatal(err)
		}
		return n, ok
	}
	if n, ok := count(ro); n != 2 || !ok {
		t.Fatalf("%d %v, want 2", n, ok)
	}
	mustCommit(t, s, set("c/3", doc()), Write{Kind: WriteDelete, Path: ParsePath("c/1")}, set("c/4", doc()))
	if n, ok := count(ro); n != 2 || !ok {
		t.Errorf("after a commit: %d %v, want 2", n, ok)
	}
	rw := begin(t, s, Principal{Admin: true}, TransactionOptions{})
	if _, ok := count(rw); ok {
		t.Error("a read-write transaction's count was not left to Scan")
	}
}

// A count reads its index and, once the table is vacuumed, nothing else: no document.
func TestCountReadsTheIndexAlone(t *testing.T) {
	const n = 3000
	for _, analyzed := range []bool{false, true} {
		t.Run(fmt.Sprintf("analyzed %v", analyzed), func(t *testing.T) {
			s, pool, log := newPlanLogStore(t, "auto")
			ctx := t.Context()
			for i := 0; i < n; i += 500 {
				var ws []Write
				for k := i; k < i+500; k++ {
					ws = append(ws, set(fmt.Sprintf("big/d%05d", k), doc("g", value.Int(int64(k%10)))), set(fmt.Sprintf("other/d%05d", k), doc()))
				}
				mustCommit(t, s, ws...)
			}
			vacuum := "VACUUM documents.documents, documents.index_entries"
			if analyzed {
				vacuum = "VACUUM ANALYZE documents.documents, documents.index_entries"
			}
			if _, err := pool.Exec(ctx, vacuum); err != nil {
				t.Fatal(err)
			}
			prefix := IndexKeyPrefix(index.ScopeCollection, nil, "big")
			for _, c := range []struct {
				name, index string
				want        int64
				run         func() (int64, error)
			}{
				{"a collection", "documents_parent", n, func() (int64, error) {
					n, _, _, err := s.Count(ctx, testDB, CountRequest{CollectionID: "big"})
					return n, err
				}},
				{"a collection group", "documents_cg", n, func() (int64, error) {
					n, _, _, err := s.Count(ctx, testDB, CountRequest{CollectionID: "big", AllDescendants: true})
					return n, err
				}},
				{"up to a limit", "documents_parent", 100, func() (int64, error) {
					n, _, _, err := s.Count(ctx, testDB, CountRequest{CollectionID: "big", Limit: 100})
					return n, err
				}},
				{"an equality", "index_entries_pkey", n / 10, func() (int64, error) {
					rd, err := s.BeginIndexRead(ctx, testDB)
					if err != nil {
						return 0, err
					}
					defer rd.Close(ctx)
					lo := AppendIndexValue(prefix, value.Int(3), false)
					n, _, err := rd.Count(ctx, IndexRange{Index: SingleFieldIndexID("big", index.ScopeCollection, "g", index.Ascending),
						Lo: lo, Hi: IndexPrefixEnd(lo)}, n)
					return n, err
				}},
			} {
				log.take()
				got, err := c.run()
				if err != nil || got != c.want {
					t.Fatalf("%s: %d %v, want %d", c.name, got, err, c.want)
				}
				found := false
				for _, p := range log.take() {
					if !strings.Contains(p.Query, "count(*)") {
						continue
					}
					found = true
					leaf := p.Plan
					for len(leaf.Plans) > 0 {
						leaf = leaf.Plans[0]
					}
					if leaf.Type != "Index Only Scan" || leaf.Index != c.index || leaf.HeapFetches > 0 || p.Plan.read() > float64(c.want) {
						t.Errorf("%s: %s, %.0f rows read, %.0f from the table; want an index only scan of %s", c.name, p.Plan,
							p.Plan.read(), leaf.HeapFetches, c.index)
					}
				}
				if !found {
					t.Errorf("%s: no count statement", c.name)
				}
			}
		})
	}
}
