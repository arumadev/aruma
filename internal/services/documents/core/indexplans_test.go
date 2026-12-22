package core

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/arumadev/aruma/internal/services/documents/index"
	"github.com/arumadev/aruma/internal/services/documents/value"
	"github.com/arumadev/aruma/internal/store/storetest"
)

// planLog collects the plans of the statements a pool runs, as auto_explain reports them to the
// client, with the rows each really read.
type planLog struct {
	mu    sync.Mutex
	plans []loggedPlan
}

type loggedPlan struct {
	Query string `json:"Query Text"`
	Plan  planNode
}

type planNode struct {
	Type        string     `json:"Node Type"`
	Relation    string     `json:"Relation Name"`
	Index       string     `json:"Index Name"`
	Rows        float64    `json:"Actual Rows"`
	Loops       float64    `json:"Actual Loops"`
	Filtered    float64    `json:"Rows Removed by Filter"`
	Rechecked   float64    `json:"Rows Removed by Index Recheck"`
	JoinFilter  float64    `json:"Rows Removed by Join Filter"`
	HeapFetches float64    `json:"Heap Fetches"`
	Plans       []planNode `json:"Plans"`
}

// read is the rows the plan's scans read, kept or not, and those its joins compared for nothing.
func (n planNode) read() float64 {
	var sum float64
	if strings.HasSuffix(n.Type, "Scan") && (n.Relation != "" || n.Index != "") {
		sum = (n.Rows + n.Filtered + n.Rechecked) * n.Loops
	}
	sum += n.JoinFilter * n.Loops
	for _, c := range n.Plans {
		sum += c.read()
	}
	return sum
}

func (n planNode) String() string {
	out := strings.TrimSpace(fmt.Sprintf("%s %s %s", n.Type, n.Relation, n.Index))
	for _, c := range n.Plans {
		out += " (" + c.String() + ")"
	}
	return out
}

func (l *planLog) notice(_ *pgconn.PgConn, n *pgconn.Notice) {
	_, plan, ok := strings.Cut(n.Message, "plan:\n")
	if !ok {
		return
	}
	var p loggedPlan
	if err := json.Unmarshal([]byte(plan), &p); err != nil {
		panic(fmt.Sprintf("a plan auto_explain sent: %v: %s", err, plan))
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.plans = append(l.plans, p)
}

func (l *planLog) take() []loggedPlan {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := l.plans
	l.plans = nil
	return out
}

// newPlanLogStore is a store on a pool of one connection that reports every statement's plan.
func newPlanLogStore(t *testing.T, planCache string) (*PGStore, *pgxpool.Pool, *planLog) {
	t.Helper()
	log := &planLog{}
	cfg := storetest.NewPool(t).Config()
	cfg.MaxConns = 1
	cfg.ConnConfig.OnNotice = log.notice
	cfg.AfterConnect = func(ctx context.Context, c *pgx.Conn) error {
		_, err := c.Exec(ctx, `LOAD 'auto_explain'; SET auto_explain.log_analyze = on; SET auto_explain.log_timing = off;
			SET auto_explain.log_format = json; SET auto_explain.log_level = notice; SET auto_explain.log_min_duration = 0;
			SET auto_explain.log_parameter_max_length = 0; SET plan_cache_mode = `+planCache)
		return err
	}
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := pool.Exec(t.Context(), `ALTER TABLE documents.documents SET (autovacuum_enabled = off);
		ALTER TABLE documents.index_entries SET (autovacuum_enabled = off);
		ALTER TABLE documents.versions SET (autovacuum_enabled = off);
		ALTER TABLE documents.changelog SET (autovacuum_enabled = off)`); err != nil {
		t.Fatal(err)
	}
	return NewPGStore(pool, Options{}), pool, log
}

// What a request reads does not depend on what Postgres knows of the tables: in a database that
// was loaded and never analyzed, in one that grew under the plans a session made while it held a
// few documents, and in an analyzed one, a statement reads about what it returns, not the
// database.
func TestStatementsUseIndexesWithoutStatistics(t *testing.T) {
	const big, page = 4000, 50
	load := func(t *testing.T, s *PGStore, from, to int) {
		for i := from; i < to; i += 500 {
			var ws []Write
			for k := i; k < min(i+500, to); k++ {
				ws = append(ws, set(fmt.Sprintf("big/d%05d", k), doc("n", value.Int(int64(k*7919%big)), "g", value.Int(int64(k%100)))))
			}
			mustCommit(t, s, ws...)
		}
	}
	for _, state := range []struct {
		name, planCache string
		warm, analyze   bool
	}{
		{"never analyzed", "auto", false, false},
		{"never analyzed, generic plans", "force_generic_plan", false, false},
		{"grown under the plans of a small database", "force_generic_plan", true, false},
		{"analyzed", "auto", false, true},
	} {
		t.Run(state.name, func(t *testing.T) {
			s, pool, log := newPlanLogStore(t, state.planCache)
			ctx := t.Context()
			// Around the big collection in name order, a small one before it and a group after it.
			mustCommit(t, s, set("a/1", doc("n", value.Int(1))), set("a/2", doc("n", value.Int(2))),
				set("z/1/msgs/1", doc("n", value.Int(1))), set("z/2/msgs/1", doc("n", value.Int(1))))
			load(t, s, 0, 5)
			var many []Path
			for i := range 100 {
				many = append(many, ParsePath(fmt.Sprintf("big/d%05d", i*37)))
			}
			type operation struct {
				name  string
				reads float64 // the most rows one statement of it may read
				run   func() error
			}
			var ops []operation
			op := func(name string, reads float64, run func() error) { ops = append(ops, operation{name, reads, run}) }
			middle := ParsePath("big/d02000")
			for _, past := range []bool{false, true} {
				at, times := func() ReadOptions { return ReadOptions{} }, 1.0
				suffix := ""
				if past {
					suffix = " at a read time"
					// Two branches, and a page's rows once from each.
					times = 2
					at = func() ReadOptions {
						_, now, err := s.Head(ctx, testDB)
						if err != nil {
							t.Fatal(err)
						}
						return ReadOptions{ReadTime: now}
					}
				}
				op("batch get"+suffix, 100+10, func() error {
					_, _, err := s.BatchGet(ctx, testDB, many, at())
					return err
				})
				op("list"+suffix, times*(page+10), func() error {
					_, err := s.ListDocuments(ctx, testDB, ListRequest{CollectionID: "big", PageSize: page, After: middle, ReadOptions: at()})
					return err
				})
				op("list a small collection"+suffix, 20, func() error {
					_, err := s.ListDocuments(ctx, testDB, ListRequest{CollectionID: "a", PageSize: page, ReadOptions: at()})
					return err
				})
				op("scan"+suffix, times*(page+10), func() error {
					_, err := s.Scan(ctx, testDB, ScanRequest{CollectionID: "big", PageSize: page, From: middle, ReadOptions: at()})
					return err
				})
				op("scan a group"+suffix, times*(page+10), func() error {
					_, err := s.Scan(ctx, testDB, ScanRequest{CollectionID: "big", AllDescendants: true, PageSize: page, From: middle, ReadOptions: at()})
					return err
				})
				op("scan a small group"+suffix, 20, func() error {
					_, err := s.Scan(ctx, testDB, ScanRequest{CollectionID: "msgs", AllDescendants: true, PageSize: page, ReadOptions: at()})
					return err
				})
				op("scan the database"+suffix, times*(page+10), func() error {
					_, err := s.Scan(ctx, testDB, ScanRequest{AllDescendants: true, PageSize: page, From: middle, ReadOptions: at()})
					return err
				})
				op("list with missing documents"+suffix, times*(page+10), func() error {
					_, err := s.ListDocuments(ctx, testDB, ListRequest{CollectionID: "big", PageSize: page, After: middle, ShowMissing: true, ReadOptions: at()})
					return err
				})
				// Its walk passes the versions of the documents "commit" replaced, 20 at a time.
				op("list collection ids"+suffix, 100, func() error {
					_, err := s.ListCollectionIDs(ctx, testDB, ListCollectionIDsRequest{ReadOptions: at()})
					return err
				})
			}
			op("read an index", 2*(page+10), func() error {
				rd, err := s.BeginIndexRead(ctx, testDB)
				if err != nil {
					return err
				}
				defer rd.Close(ctx)
				id := SingleFieldIndexID("big", index.ScopeCollection, "n", index.Descending)
				hits, _, err := rd.Scan(ctx, IndexRange{Index: id, Limit: page})
				if err != nil {
					return err
				}
				ps := make([]Path, len(hits))
				for i, h := range hits {
					ps[i] = h.Path
				}
				_, err = rd.DocumentsWithin(ctx, ps, 1<<20)
				return err
			})
			op("read the changes since a commit", 20, func() error {
				seq, _, err := s.Head(ctx, testDB)
				if err != nil {
					return err
				}
				mustCommit(t, s, set("a/3", doc("n", value.Int(3))))
				rd, err := s.BeginIndexRead(ctx, testDB)
				if err != nil {
					return err
				}
				err = rd.ChangedSince(ctx, seq, ChangeScope{CollectionID: "a"}, func(Document) error { return nil })
				rd.Close(ctx)
				if err != nil {
					return err
				}
				_, _, _, err = s.LoggedCommits(ctx, testDB, seq, 10)
				return err
			})
			written := int64(0)
			// A commit's update joins its documents to its writes: 20 by 20 at most.
			op("commit", 20*20+100, func() error {
				var ws []Write
				written++
				for i := range 20 {
					ws = append(ws, set(fmt.Sprintf("big/d%05d", i*3), doc("n", value.Int(-written), "g", value.Int(written))))
				}
				_, err := s.Commit(ctx, testDB, ws)
				return err
			})
			if state.warm {
				if _, err := pool.Exec(ctx, "ANALYZE documents.documents, documents.index_entries, documents.versions, documents.changelog"); err != nil {
					t.Fatal(err)
				}
				for _, o := range ops {
					if err := o.run(); err != nil {
						t.Fatalf("%s: %v", o.name, err)
					}
				}
			}
			load(t, s, 5, big)
			if state.analyze {
				if _, err := pool.Exec(ctx, "ANALYZE documents.documents, documents.index_entries, documents.versions, documents.changelog"); err != nil {
					t.Fatal(err)
				}
			}
			for _, o := range ops {
				log.take()
				if err := o.run(); err != nil {
					t.Fatalf("%s: %v", o.name, err)
				}
				plans := log.take()
				if len(plans) == 0 {
					t.Fatalf("%s: auto_explain reported no plan", o.name)
				}
				for _, p := range plans {
					if n := p.Plan.read(); n > o.reads {
						t.Errorf("%s: a statement read %.0f rows, more than %.0f:\n%s\n%s", o.name, n, o.reads, firstLine(p.Query), p.Plan)
					}
				}
			}
		})
	}
}

func firstLine(s string) string {
	l, _, _ := strings.Cut(s, "\n")
	return l
}
