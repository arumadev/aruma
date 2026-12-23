package app

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/arumadev/aruma/internal/config"
	"github.com/arumadev/aruma/internal/platform/crypto"
	"github.com/arumadev/aruma/internal/services/auth/tokens"
	"github.com/arumadev/aruma/internal/store/storetest"
)

// Serve refuses a master key that opens none of the stored signing keys, and changes nothing; it
// starts in every state an operator may rightly be in.
func TestServeChecksTheMasterKey(t *testing.T) {
	right, wrong := bytes.Repeat([]byte{1}, 32), bytes.Repeat([]byte{2}, 32)
	db := storetest.NewDB(t)
	pool, err := pgxpool.New(t.Context(), db)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	exec := func(sql string) {
		t.Helper()
		if _, err := pool.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	// serve runs Serve until it is up, then stops it; it returns Serve's error and its log.
	serve := func(master []byte) (error, string) {
		t.Helper()
		env := map[string]string{
			"ARUMA_DATABASE_URL": db, "ARUMA_PUBLIC_URL": "http://127.0.0.1", "ARUMA_LISTEN": "127.0.0.1:0",
			"ARUMA_METRICS_LISTEN": "", "ARUMA_MASTER_KEY": base64.StdEncoding.EncodeToString(master),
		}
		cfg, err := config.Load("", func(k string) string { return env[k] })
		if err != nil {
			t.Fatal(err)
		}
		ctx, stop := context.WithCancel(t.Context())
		defer stop()
		logs := &lockedBuffer{}
		done := make(chan error, 1)
		go func() { done <- Serve(ctx, cfg, slog.New(slog.NewTextHandler(logs, nil)), "test") }()
		up := time.NewTicker(10 * time.Millisecond)
		defer up.Stop()
		for {
			select {
			case err := <-done:
				return err, logs.String()
			case <-up.C:
				if strings.Contains(logs.String(), "starting aruma") {
					stop()
				}
			}
		}
	}
	starts := func(state string, master []byte) string {
		t.Helper()
		err, logs := serve(master)
		if err != nil || !strings.Contains(logs, "starting aruma") {
			t.Errorf("%s: %v, want a start", state, err)
		}
		return logs
	}
	refused := func(state string, master []byte) {
		t.Helper()
		// Every row of the three schemas a start writes to.
		contents := func() string {
			t.Helper()
			var out string
			if err := pool.QueryRow(t.Context(), `SELECT string_agg(c.oid::regclass || ' ' ||
				(xpath('/row/n/text()', query_to_xml(format('SELECT count(*) || '' '' || coalesce(max(xmin::text::bigint), 0) AS n FROM %s', c.oid::regclass), false, true, '')))[1]::text, E'\n' ORDER BY c.oid)
				FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
				WHERE c.relkind = 'r' AND n.nspname IN ('auth', 'control', 'events')`).Scan(&out); err != nil {
				t.Fatal(err)
			}
			return out
		}
		before := contents()
		err, logs := serve(master)
		if err == nil || !strings.Contains(err.Error(), "ARUMA_MASTER_KEY") || strings.Contains(logs, "starting aruma") {
			t.Errorf("%s: %v, want a refusal that names ARUMA_MASTER_KEY", state, err)
		}
		if after := contents(); after != before {
			t.Errorf("%s: the refused start wrote something:\n%s\nthen\n%s", state, before, after)
		}
	}
	sign := func(master []byte, project int64) *tokens.Manager {
		t.Helper()
		keys, err := crypto.NewKeys(master)
		if err != nil {
			t.Fatal(err)
		}
		m := tokens.NewManager(pool, keys)
		if _, err := m.Sign(t.Context(), project, tokens.IDToken, json.RawMessage(`{}`)); err != nil {
			t.Fatal(err)
		}
		return m
	}

	starts("a fresh database", wrong)
	starts("a fresh database, another key", right)
	exec(`INSERT INTO control.accounts (id, email, password_hash) VALUES ('6ba7b810-9dad-11d1-80b4-00c04fd430c8', 'o@example.com', 'x')`)
	starts("an account and no token yet", wrong)

	m := sign(right, 1)
	starts("the right key", right)
	refused("another key", wrong)
	for _, emergency := range []bool{false, true} {
		if err := m.Rotate(t.Context(), 1, tokens.IDToken, emergency); err != nil {
			t.Fatal(err)
		}
		if logs := starts("after a rotation", right); strings.Contains(logs, "another master key") {
			t.Errorf("a warning after a rotation: %s", logs)
		}
		refused("another key after a rotation", wrong)
	}

	// Keys another master key sealed, left by a start from before this check. More than a page of
	// them sort before the ones that open: the right key still starts, and says so.
	sign(wrong, 2)
	exec(`INSERT INTO auth.signing_keys (kid, project_number, purpose, state, private_key_enc, public_jwk)
		SELECT lpad(n::text, 40, '0'), 100 + n, purpose, state, private_key_enc, public_jwk
		FROM auth.signing_keys, generate_series(1, 150) n WHERE project_number = 2 AND state = 'active'`)
	if logs := starts("the right key beside keys of another", right); !strings.Contains(logs, "another master key") {
		t.Errorf("no warning about the keys that do not open: %s", logs)
	}
	refused("a third key", bytes.Repeat([]byte{3}, 32))
	exec(`DELETE FROM auth.signing_keys WHERE project_number = 1`)
	refused("only another key's rows", right)

	// Destroyed keys hold nothing to open.
	exec(`UPDATE auth.signing_keys SET state = 'destroyed', private_key_enc = NULL`)
	starts("destroyed keys alone", right)
}
