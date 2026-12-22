package core

import (
	"context"

	"github.com/arumadev/aruma/internal/services/rtdb/queries"
)

// mergeWriter is a StoreTx that can write the children of an update at once.
type mergeWriter interface {
	// WriteAll writes values at paths of which none is a priority's nor contains another, as
	// one Write each would. When it cannot, it writes nothing and reports false.
	WriteAll(ctx context.Context, paths []Path, values []*Node) (bool, error)
}

// storeAll is store, with the children of an update in a few statements whatever their number
// when the storage can. The writer holds up every client of the database while it stores a
// change, and one Write a child, several statements each, took seconds for a few thousand.
func (ch Change) storeAll(ctx context.Context, tx StoreTx) error {
	mw, ok := tx.(mergeWriter)
	if !ok || len(ch.Merge) < 2 {
		return ch.store(ctx, tx)
	}
	paths, values := make([]Path, len(ch.Merge)), make([]*Node, len(ch.Merge))
	for i, c := range ch.Merge {
		if c.Path.IsPriority() {
			return ch.store(ctx, tx) // the order of its children matters
		}
		paths[i], values[i] = ch.Path.Join(c.Path), c.Value
	}
	done, err := mw.WriteAll(ctx, paths, values)
	if err != nil || done {
		return err
	}
	return ch.store(ctx, tx)
}

// WriteAll implements mergeWriter. The rows stored at the paths' ancestors decide whether it can:
// a leaf there would become an object, and an object with a priority may lose it with its last
// child, which Write settles one path at a time.
func (t *pgTx) WriteAll(ctx context.Context, paths []Path, values []*Node) (bool, error) {
	above := map[string]bool{}
	deletes := false
	for i, p := range paths {
		deletes = deletes || values[i] == nil
		for j := range p {
			above[p[:j].String()] = true
		}
	}
	ancestors := make([]string, 0, len(above))
	for p := range above {
		ancestors = append(ancestors, p)
	}
	rs, err := t.q.ReadRows(ctx, queries.ReadRowsParams{DatabaseID: t.db.ID, Paths: ancestors})
	if err != nil {
		return false, err
	}
	for _, r := range rs {
		if r.Value != nil || deletes {
			return false, nil
		}
	}
	at := make([]string, len(paths))
	var rows []row
	for i, p := range paths {
		at[i] = p.String()
		rows = append(rows, rowsOf(p, values[i])...)
	}
	if err := t.q.DeleteRows(ctx, queries.DeleteRowsParams{DatabaseID: t.db.ID, Paths: at}); err != nil {
		return false, err
	}
	if err := t.q.DeleteBelow(ctx, queries.DeleteBelowParams{DatabaseID: t.db.ID, Paths: at}); err != nil {
		return false, err
	}
	return true, dataError(t.insert(ctx, rows))
}
