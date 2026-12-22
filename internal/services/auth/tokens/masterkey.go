package tokens

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/arumadev/aruma/internal/platform/crypto"
	"github.com/arumadev/aruma/internal/services/auth/queries"
)

// masterKeyPage is how many stored keys CheckMasterKey reads at once.
const masterKeyPage = 100

// CheckMasterKey reports whether keys come from the master key the database was encrypted with,
// by opening a stored signing key: one exists once any project has issued a token. It only reads.
//
// One key that opens is enough. A server that once ran under another master key left keys sealed
// with it beside the rest (a project whose first token it issued), and the right key must still
// start. unreadable counts the keys tried before one opened. When none opens it is an error; when
// none is stored there is nothing to check.
func CheckMasterKey(ctx context.Context, pool *pgxpool.Pool, keys *crypto.Keys) (unreadable int, err error) {
	q := queries.New(pool)
	after := ""
	for {
		rows, err := q.ListSealedKeys(ctx, queries.ListSealedKeysParams{After: after, PageSize: masterKeyPage})
		if err != nil {
			return unreadable, fmt.Errorf("check the master key: %w", err)
		}
		for _, r := range rows {
			if _, err := keys.Open(r.PrivateKeyEnc, aad(r.Kid)); err == nil {
				return unreadable, nil
			}
			unreadable++
		}
		if len(rows) < masterKeyPage {
			break
		}
		after = rows[len(rows)-1].Kid
	}
	if unreadable > 0 {
		return unreadable, fmt.Errorf("ARUMA_MASTER_KEY (master_key) is not the key this database was encrypted with: "+
			"it opens none of the %d signing keys stored. Start with the original key; nothing was changed", unreadable)
	}
	return 0, nil
}
