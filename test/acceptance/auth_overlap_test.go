package acceptance

import (
	"context"
	"testing"
	"time"
)

// whileUserLocked sends a request that must lock the user's row while another transaction holds
// it, runs the statements in that transaction once the request waits, commits, and returns the
// request's answer: a change that commits between a request's checks and its own transaction.
func (p *authProject) whileUserLocked(uid string, request func() *Response, statements ...string) *Response {
	t := p.env.t
	t.Helper()
	ctx := context.Background()
	tx, err := p.env.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT 1 FROM auth.users WHERE uid = $1 FOR UPDATE`, uid); err != nil {
		t.Fatal(err)
	}
	done := make(chan *Response, 1)
	go func() { done <- request() }()
	for waiting, end := false, time.Now().Add(10*time.Second); !waiting; {
		if err := p.env.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock')`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if !waiting && time.Now().After(end) {
			t.Fatal("the request never waited for the user's row")
		}
		time.Sleep(5 * time.Millisecond)
	}
	for _, sql := range statements {
		if _, err := tx.Exec(ctx, sql, uid); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	return <-done
}

const revokeUser = `UPDATE auth.users SET tokens_valid_after = date_trunc('second', now()) + interval '1 second' WHERE uid = $1`

// A request decides on the user as it is when it commits, not as it was when the request came:
// checking or hashing a password queues for a slot, long enough for another change to commit.
func TestAuthDecidesOnTheLockedUser(t *testing.T) {
	e := newEnv(t, nil)
	p := e.authProject("chat-app")
	p.owner.mustOK(p.owner.do("PATCH", "/console/v1/projects/"+p.id+"/auth/config", map[string]any{"anonymousEnabled": true}))
	signUp := func(email string) *Response {
		return ok(t, p.call(itk+"accounts:signUp", map[string]any{"email": email, "password": "secret1"}))
	}
	signIn := func(email string) func() *Response {
		return func() *Response {
			return p.call(itk+"accounts:signInWithPassword", map[string]any{"email": email, "password": "secret1"})
		}
	}

	// A sign-in with the old password that overlaps a password change starts no session: it would
	// be dated after the revocation and outlive it.
	u := signUp("changed@example.com")
	ok(t, p.call(itk+"accounts:signUp", map[string]any{"email": "other@example.com", "password": "another-1"}))
	authErr(t, p.whileUserLocked(u.str("localId"), signIn("changed@example.com"), revokeUser,
		`UPDATE auth.user_passwords SET hash = (SELECT p.hash FROM auth.user_passwords p JOIN auth.users o USING (uid)
			WHERE o.email = 'other@example.com') WHERE uid = $1`), "INVALID_LOGIN_CREDENTIALS")

	// Nor does one that overlaps the account being disabled.
	u = signUp("disabled@example.com")
	authErr(t, p.whileUserLocked(u.str("localId"), signIn("disabled@example.com"),
		`UPDATE auth.users SET disabled = true WHERE uid = $1`), "USER_DISABLED")

	// A new password from a session revoked in the meantime would undo what revoked it.
	u = signUp("revoked@example.com")
	authErr(t, p.whileUserLocked(u.str("localId"), func() *Response {
		return p.call(itk+"accounts:update", map[string]any{"idToken": u.str("idToken"), "password": "stolen-1"})
	}, revokeUser), "TOKEN_EXPIRED")
	ok(t, signIn("revoked@example.com")())

	// Two profile updates at once each keep the other's field.
	u = signUp("profile@example.com")
	ok(t, p.whileUserLocked(u.str("localId"), func() *Response {
		return p.call(itk+"accounts:update", map[string]any{"idToken": u.str("idToken"), "displayName": "Sara"})
	}, `UPDATE auth.users SET photo_url = 'https://example.com/a.png' WHERE uid = $1`))
	got := lookupUser(t, p, u.str("idToken"))
	assertEqual(t, "display name", got["displayName"], any("Sara"))
	assertEqual(t, "photo", got["photoUrl"], any("https://example.com/a.png"))

	// An anonymous user upgraded twice at once keeps the first email and password.
	u = ok(t, p.call(itk+"accounts:signUp", map[string]any{}))
	authErr(t, p.whileUserLocked(u.str("localId"), func() *Response {
		return p.call(itk+"accounts:signUp", map[string]any{"idToken": u.str("idToken"), "email": "second@example.com", "password": "secret2"})
	}, `UPDATE auth.users SET email = 'first@example.com' WHERE uid = $1`,
		`INSERT INTO auth.user_passwords (project_number, tenant_id, uid, algorithm, hash)
			SELECT u.project_number, u.tenant_id, u.uid, 'argon2id', p.hash FROM auth.users u, auth.user_passwords p
			WHERE u.uid = $1 LIMIT 1`), "PROVIDER_ALREADY_LINKED")

	// A user deleted in the meantime is a deleted user, not a server error.
	u = signUp("deleted@example.com")
	authErr(t, p.whileUserLocked(u.str("localId"), func() *Response {
		return p.call(itk+"accounts:update", map[string]any{"idToken": u.str("idToken"), "displayName": "x"})
	}, `DELETE FROM auth.users WHERE uid = $1`), "USER_NOT_FOUND")
}
