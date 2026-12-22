package acceptance

import (
	"context"
	"testing"
)

// An email is stored and returned in lower case, as in Firebase, however it was typed (phones
// capitalise the first letter), so rules that compare request.auth.token.email hold.
func TestAuthEmailIsLowerCase(t *testing.T) {
	e := newEnv(t, nil)
	p := e.authProject("chat-app")
	up := ok(t, p.call(itk+"accounts:signUp", map[string]any{"email": "Sara.Ali@Example.COM", "password": "secret1"}))
	assertEqual(t, "email", up.str("email"), "sara.ali@example.com")
	in := ok(t, p.call(itk+"accounts:signInWithPassword", map[string]any{"email": "SARA.ALI@example.com", "password": "secret1"}))
	assertEqual(t, "email in the user", lookupUser(t, p, in.str("idToken"))["email"], any("sara.ali@example.com"))

	// An account from before the rule kept its case: sending its address again is no change of
	// address, and its verification stays.
	if _, err := e.Pool.Exec(context.Background(), `UPDATE auth.users SET email = 'Sara.Ali@example.com', email_verified = true;
		UPDATE auth.project_config SET enumeration_protection = false`); err != nil {
		t.Fatal(err)
	}
	r := ok(t, p.call(itk+"accounts:update", map[string]any{"idToken": in.str("idToken"), "email": "Sara.Ali@example.com"}))
	assertEqual(t, "email", r.str("email"), "sara.ali@example.com")
	assertEqual(t, "still verified", r.JSON["emailVerified"], any(true))
}
