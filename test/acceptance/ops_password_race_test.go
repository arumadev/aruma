package acceptance

import (
	"context"
	"testing"
	"time"
)

// A sign-in or a CLI token whose password check ran before the owner's recovery and whose insert
// comes after it must not outlive it.
func TestCredentialsInFlightDoNotSurviveAPasswordReset(t *testing.T) {
	e := newEnv(t, nil)
	e.owner()
	ctx := context.Background()

	// blocked runs f while a transaction holds the account's row, resets the password in that
	// transaction as ResetPassword does, and returns f's response.
	blocked := func(f func() *Response) *Response {
		t.Helper()
		tx, err := e.Pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		for _, q := range []string{
			"UPDATE control.accounts SET password_hash = password_hash || 'x'",
			"UPDATE control.sessions SET revoked_at = now() WHERE revoked_at IS NULL",
		} {
			if _, err := tx.Exec(ctx, q); err != nil {
				t.Fatal(err)
			}
		}
		out := make(chan *Response, 1)
		go func() { out <- f() }()
		time.Sleep(500 * time.Millisecond) // the password check, against the old hash
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		return <-out
	}
	other := e.client()
	other.login("owner@example.com", testPassword)
	r := blocked(func() *Response {
		return other.do("POST", "/console/v1/me/tokens", map[string]any{"name": "cli", "currentPassword": testPassword})
	})
	expect(t, r, 401, "UNAUTHENTICATED")
	if _, err := e.Pool.Exec(ctx, "UPDATE control.accounts SET password_hash = left(password_hash, -1)"); err != nil {
		t.Fatal(err)
	}
	r = blocked(func() *Response {
		return e.client().do("POST", "/console/v1/auth:login", map[string]any{"email": "owner@example.com", "password": testPassword})
	})
	expect(t, r, 401, "UNAUTHENTICATED")
}
