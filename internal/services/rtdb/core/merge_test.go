package core

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/arumadev/aruma/internal/store/storetest"
)

// countingTracer counts the statements a pool runs.
type countingTracer struct{ n atomic.Int64 }

func (c *countingTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	c.n.Add(1)
	return ctx
}
func (c *countingTracer) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// An update costs the writer a few statements whatever the number of its paths: at several a
// path, one of 75,000, some 800 KB, held up every client of the database for 30 s and failed.
func TestLargeUpdateTakesFewStatements(t *testing.T) {
	tracer := &countingTracer{}
	cfg := storetest.NewPool(t).Config()
	cfg.ConnConfig.Tracer = tracer
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	s := newTestService(t, NewPGStore(pool), Options{})
	a := open(t, s, "chat-app-default-rtdb", admin)
	if _, err := set(a, "/f", `{"k1":{"old":1},"k2":2,"keep":3}`, nil); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for i := range 1000 {
		fmt.Fprintf(&b, `,"k%d/v":%d`, i+3, i)
	}
	tracer.n.Store(0)
	if err := update(a, "/f", `{"k1":1,"k2":{"x":2}`+b.String()+`}`); err != nil {
		t.Fatal(err)
	}
	if n := tracer.n.Load(); n > 20 {
		t.Errorf("%d statements for an update of 1002 paths", n)
	}
	if got, _ := get(a, "/f/k1"); got != `1` {
		t.Errorf("k1: %s", got)
	}
	if got, _ := get(a, "/f/k1002"); got != `{"v":999}` {
		t.Errorf("k1002: %s", got)
	}
}

// Random updates leave the same data, whether their children are written at once or one by one:
// over leaves, objects with priorities, deletions and paths that share a prefix.
func TestStoreAllMatchesStore(t *testing.T) {
	ctx := context.Background()
	store := NewPGStore(storetest.NewPool(t))
	r := rand.New(rand.NewPCG(1, 2))
	keys := []string{"a", "b", "a b", "a0", "a-"}
	values := []string{`1`, `"x"`, `null`, `{"a":1,"b":{"a":2}}`, `{".value":1,".priority":2}`, `{".priority":3,"b":1}`}
	atOnce := 0
	for i := range 40 {
		once, err := store.OpenDatabase(ctx, 482915736204, fmt.Sprintf("once%d-default-rtdb", i))
		if err != nil {
			t.Fatal(err)
		}
		each, err := store.OpenDatabase(ctx, 482915736204, fmt.Sprintf("each%d-default-rtdb", i))
		if err != nil {
			t.Fatal(err)
		}
		for range 8 {
			data := map[string]json.RawMessage{}
			for range 2 + r.IntN(4) {
				p := make([]string, 1+r.IntN(3))
				for j := range p {
					p[j] = keys[r.IntN(len(keys))]
				}
				data[strings.Join(p, "/")] = json.RawMessage(values[r.IntN(len(values))])
			}
			raw, _ := json.Marshal(data)
			w, err := ParseUpdate(nil, raw, 1<<20)
			if err != nil {
				continue // overlapping paths
			}
			ch := Change{Path: w.Path, Merge: w.Update}
			var got [2]string
			for k, db := range []DatabaseInfo{once, each} {
				tx, err := store.Begin(ctx, db)
				if err != nil {
					t.Fatal(err)
				}
				if k == 0 {
					err = ch.storeAll(ctx, tx)
				} else {
					err = ch.store(ctx, tx)
				}
				if err != nil {
					t.Fatalf("%s: %v", raw, err)
				}
				n, err := tx.Read(ctx, nil)
				if err != nil {
					t.Fatal(err)
				}
				got[k] = string(n.ExportJSON())
				if err := tx.Commit(ctx); err != nil {
					t.Fatal(err)
				}
			}
			if got[0] != got[1] {
				t.Fatalf("update %s\n at once    %s\n one by one %s", raw, got[0], got[1])
			}
			atOnce++
		}
	}
	if atOnce < 50 {
		t.Errorf("only %d updates compared", atOnce)
	}
}
