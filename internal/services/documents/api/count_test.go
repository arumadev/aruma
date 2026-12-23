package api_test

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/arumadev/aruma/internal/services/documents/api"
	"github.com/arumadev/aruma/internal/services/documents/core"
	"github.com/arumadev/aruma/internal/services/documents/query"
	"github.com/arumadev/aruma/internal/services/documents/value"
	pb "github.com/arumadev/aruma/internal/services/documents/wire/pb/firestorepb"
)

// Counts without documents (count.go): every count must be the reference path's, which reads
// each document, whatever counted it.

// countOf is a count, up to upTo when it is not negative.
func countOf(alias string, upTo int64) *pb.StructuredAggregationQuery_Aggregation {
	c := &pb.StructuredAggregationQuery_Aggregation_Count{}
	if upTo >= 0 {
		c.UpTo = wrapperspb.Int64(upTo)
	}
	return &pb.StructuredAggregationQuery_Aggregation{Alias: alias, Operator: &pb.StructuredAggregationQuery_Aggregation_Count_{Count: c}}
}

// countQuery is a random query for a count: half of them of a whole collection or group.
func (g *gen) countQuery() (*pb.StructuredQuery, []*pb.StructuredAggregationQuery_Aggregation) {
	sq := g.query()
	if g.r.IntN(2) == 0 {
		sq.Where, sq.OrderBy, sq.StartAt, sq.EndAt = nil, nil, nil, nil
		if g.r.IntN(3) == 0 {
			sq.OrderBy = []*pb.StructuredQuery_Order{order("__name__", g.r.IntN(2) == 0)}
		}
	}
	if g.r.IntN(2) == 0 {
		sq.Limit = nil
	}
	aggs := []*pb.StructuredAggregationQuery_Aggregation{countOf("n", int64(g.r.IntN(12)-6))}
	if g.r.IntN(3) == 0 {
		aggs = append(aggs, countOf("m", int64(g.r.IntN(40)-20)))
	}
	return sq, aggs
}

// aggregateIn runs an aggregation in a transaction it begins, and returns its answer.
func (p *planEnv) aggregateIn(t *testing.T, svc *api.Service, sq *pb.StructuredQuery,
	aggs []*pb.StructuredAggregationQuery_Aggregation, o *pb.TransactionOptions) answer {
	t.Helper()
	var out answer
	var id []byte
	out.err = svc.RunAggregationQuery(t.Context(), p.call, &pb.RunAggregationQueryRequest{Parent: docsRoot,
		QueryType: &pb.RunAggregationQueryRequest_StructuredAggregationQuery{StructuredAggregationQuery: &pb.StructuredAggregationQuery{
			QueryType: &pb.StructuredAggregationQuery_StructuredQuery{StructuredQuery: sq}, Aggregations: aggs}},
		ConsistencySelector: &pb.RunAggregationQueryRequest_NewTransaction{NewTransaction: o},
	}, func(r *pb.RunAggregationQueryResponse) error {
		if len(r.GetTransaction()) > 0 {
			id = r.GetTransaction()
		}
		if r.GetResult() != nil {
			out.agg = r.GetResult()
		}
		return nil
	})
	if id != nil {
		_, _ = svc.Rollback(t.Context(), p.call, &pb.RollbackRequest{Database: docsRoot[:len(docsRoot)-len("/documents")], Transaction: id})
	}
	return out
}

func countsServed() int64 { return query.ServedCount(query.PathCount) }

// TestCountDifferential counts random queries over random documents, whole collections and groups
// among them, at the latest commit, at past read times and in transactions.
func TestCountDifferential(t *testing.T) {
	p, g := differentialSetup(t)
	ctx := t.Context()
	// Read times between commits that update, delete and create.
	var times []time.Time
	for range 12 {
		writes := map[string]core.Write{}
		for range 12 {
			path := g.names[g.r.IntN(len(g.names))]
			switch g.r.IntN(4) {
			case 0:
				writes[path] = core.Write{Kind: core.WriteDelete, Path: core.ParsePath(path)}
			case 1:
				path = g.path()
				g.names = append(g.names, path)
				fallthrough
			default:
				writes[path] = setDoc(path, g.fields())
			}
		}
		var ws []core.Write
		for _, path := range slices.Sorted(maps.Keys(writes)) {
			ws = append(ws, writes[path])
		}
		res, err := p.env.Store.Commit(ctx, p.db, ws)
		if err != nil {
			t.Fatal(err)
		}
		times = append(times, res.CommitTime)
	}
	n := 1500
	if testing.Short() {
		n = 300
	}
	served := map[string]int{}
	for i := range n {
		sq, aggs := g.countQuery()
		kind := "latest"
		run := func(svc *api.Service) answer { return p.run(ctx, svc, sq, aggs) }
		switch g.r.IntN(5) {
		case 0:
			kind = "read time"
			at := times[g.r.IntN(len(times))]
			run = func(svc *api.Service) answer { a, _ := p.runAt(ctx, svc, sq, aggs, at); return a }
		case 1:
			kind = "read-only transaction"
			ro := &pb.TransactionOptions_ReadOnly{}
			if g.r.IntN(2) == 0 {
				ro.ConsistencySelector = &pb.TransactionOptions_ReadOnly_ReadTime{ReadTime: timestamppb.New(times[g.r.IntN(len(times))])}
			}
			run = func(svc *api.Service) answer {
				return p.aggregateIn(t, svc, sq, aggs, &pb.TransactionOptions{Mode: &pb.TransactionOptions_ReadOnly_{ReadOnly: ro}})
			}
		case 2:
			kind = "read-write transaction"
			run = func(svc *api.Service) answer {
				return p.aggregateIn(t, svc, sq, aggs, &pb.TransactionOptions{Mode: &pb.TransactionOptions_ReadWrite_{
					ReadWrite: &pb.TransactionOptions_ReadWrite{}}})
			}
		}
		names, entries := countsServed(), indexServed()
		got := run(p.env.Service)
		switch {
		case got.err != nil:
			served[kind+", error"]++
		case countsServed() > names:
			served[kind+", names"]++
		case indexServed() > entries:
			served[kind+", index"]++
		default:
			served[kind+", reference"]++
		}
		if want := run(p.env.Reference); !got.equal(want) {
			t.Errorf("count %d (%s) %v %v:\ngot       %v\nreference %v", i, kind, sq, aggs, got, want)
		}
	}
	t.Logf("%d counts: %v", n, served)
	for _, kind := range []string{"latest, names", "latest, index", "read time, names", "read-only transaction, names"} {
		if served[kind] < n/50 {
			t.Errorf("only %d of %d counts were %s", served[kind], n, kind)
		}
	}
}

// TestCountEntriesOnly proves which counts read no document, and that one an index leaves
// something of to check does.
func TestCountEntriesOnly(t *testing.T) {
	p := newPlanEnv(t)
	ctx := t.Context()
	var ws []core.Write
	for i := range 40 {
		ws = append(ws, setDoc(fmt.Sprintf("c/d%02d", i), value.Map(value.Field{Name: "a", Value: value.Int(int64(i % 4))},
			value.Field{Name: "b", Value: value.Int(int64(i % 5))},
			value.Field{Name: "tags", Value: value.Array(value.Int(int64(i%3)), value.Int(int64(i%3)), value.Int(9))})))
	}
	p.commit(t, ws...)
	// The documents' bodies are gone: a count that reads one fails.
	if _, err := p.env.Pool.Exec(ctx, `UPDATE documents.documents SET doc = '\xff'`); err != nil {
		t.Fatal(err)
	}
	eq, ge := pb.StructuredQuery_FieldFilter_EQUAL, pb.StructuredQuery_FieldFilter_GREATER_THAN_OR_EQUAL
	in, contains := pb.StructuredQuery_FieldFilter_IN, pb.StructuredQuery_FieldFilter_ARRAY_CONTAINS
	and, or := pb.StructuredQuery_CompositeFilter_AND, pb.StructuredQuery_CompositeFilter_OR
	ref := func(id string) value.Value { return value.Reference(docsRoot + "/c/" + id) }
	for _, c := range []struct {
		name  string
		where *pb.StructuredQuery_Filter
		order []*pb.StructuredQuery_Order
		want  int64 // -1: it reads documents
	}{
		{"a collection", nil, nil, 40},
		{"a collection by name descending", nil, []*pb.StructuredQuery_Order{order("__name__", true)}, 40},
		{"the documents with a field", nil, []*pb.StructuredQuery_Order{order("b", true)}, 40},
		{"an equality", fieldFilter("a", eq, value.Int(3)), nil, 10},
		{"a range", fieldFilter("a", ge, value.Int(2)), nil, 20},
		{"two equalities", composite(and, fieldFilter("a", eq, value.Int(3)), fieldFilter("b", eq, value.Int(1))), nil, 2},
		{"an equality and a range of names", composite(and, fieldFilter("a", eq, value.Int(3)), fieldFilter("__name__", ge, ref("d20"))), nil, 5},
		{"an in", fieldFilter("a", in, value.Array(value.Int(1), value.Int(3), value.Int(77))), nil, 20},
		{"an array-contains", fieldFilter("tags", contains, value.Int(1)), nil, 13},
		{"an or of two values", composite(or, fieldFilter("a", eq, value.Int(1)), fieldFilter("a", eq, value.Int(2))), nil, 20},
		{"an or of two fields", composite(or, fieldFilter("a", eq, value.Int(1)), fieldFilter("b", eq, value.Int(2))), nil, -1},
		{"an array-contains-any", fieldFilter("tags", pb.StructuredQuery_FieldFilter_ARRAY_CONTAINS_ANY,
			value.Array(value.Int(1), value.Int(9))), nil, -1},
		{"a !=", fieldFilter("a", pb.StructuredQuery_FieldFilter_NOT_EQUAL, value.Int(1)), nil, -1},
	} {
		got := p.run(ctx, p.env.Service, &pb.StructuredQuery{From: from("c", false), Where: c.where, OrderBy: c.order},
			[]*pb.StructuredAggregationQuery_Aggregation{countOf("n", -1)})
		switch {
		case c.want < 0 && got.err == nil:
			t.Errorf("%s: counted %v without its documents", c.name, got.agg)
		case c.want >= 0 && (got.err != nil || got.agg.GetAggregateFields()["n"].GetIntegerValue() != c.want):
			t.Errorf("%s: %v, want %d", c.name, got, c.want)
		}
	}
}

// TestCountUnderCommits counts while documents are created, changed and deleted: each count must
// be the reference path's at the read time it answered at.
func TestCountUnderCommits(t *testing.T) {
	p, g := differentialSetup(t)
	ctx := t.Context()
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for w := range 3 {
		wg.Go(func() {
			r := rand.New(rand.NewPCG(uint64(w), 7))
			for {
				select {
				case <-stop:
					return
				default:
				}
				var ws []core.Write
				for _, i := range r.Perm(60)[:1+r.IntN(5)] {
					path := fmt.Sprintf("%s/w%d-%d", []string{"c", "x/1/g"}[i%2], w, i)
					if r.IntN(3) == 0 {
						ws = append(ws, core.Write{Kind: core.WriteDelete, Path: core.ParsePath(path)})
					} else {
						ws = append(ws, setDoc(path, value.Map(value.Field{Name: "a", Value: value.Int(int64(r.IntN(3)))},
							value.Field{Name: "b", Value: value.Int(int64(r.IntN(3)))})))
					}
				}
				if _, err := p.env.Store.Commit(ctx, p.db, ws); err != nil {
					t.Errorf("a commit: %v", err)
					return
				}
			}
		})
	}
	n := 400
	if testing.Short() {
		n = 80
	}
	eq := pb.StructuredQuery_FieldFilter_EQUAL
	served := countsServed() + indexServed()
	for i := range n {
		sq := &pb.StructuredQuery{From: from("c", false)}
		if g.r.IntN(2) == 0 {
			sq.From = from("g", true)
		}
		switch g.r.IntN(3) {
		case 0:
			sq.Where = fieldFilter("a", eq, value.Int(int64(g.r.IntN(3))))
		case 1:
			sq.Where = composite(pb.StructuredQuery_CompositeFilter_AND, fieldFilter("a", eq, value.Int(int64(g.r.IntN(3)))),
				fieldFilter("b", eq, value.Int(int64(g.r.IntN(3)))))
		}
		aggs := []*pb.StructuredAggregationQuery_Aggregation{countOf("n", -1)}
		var at time.Time
		if i%4 == 0 {
			// A read time of now, past the last commit: it waits for the commit under way.
			at = time.Now().UTC().Truncate(time.Microsecond)
		}
		got, rt := p.runAt(ctx, p.env.Service, sq, aggs, at)
		if got.err != nil {
			t.Fatalf("count %d: %v", i, got.err)
		}
		if want, _ := p.runAt(ctx, p.env.Reference, sq, aggs, rt); !got.equal(want) {
			t.Errorf("count %d %v at %v: %v, the reference path %v", i, sq, rt, got, want)
		}
	}
	close(stop)
	wg.Wait()
	if got := countsServed() + indexServed() - served; got < int64(n)/2 {
		t.Errorf("%d of %d counts were served without documents", got, n)
	}
}
