package acceptance

import (
	"context"
	"testing"
)

// A password can be linked to the address the account already has: after Google sign-in, and again
// after the password was unlinked. Another account's address stays taken.
func TestAuthLinkPasswordToOwnEmail(t *testing.T) {
	x := newIdPEnv(t)
	token := x.google.idToken(googleClient, googleClaims("g-own", "own@gmail.com", true))
	in := ok(t, x.direct("google.com", token, "", ""))
	link := func(idToken, email, password string) *Response {
		return x.call(itk+"accounts:signUp", map[string]any{"idToken": idToken, "email": email, "password": password})
	}
	linked := ok(t, link(in.str("idToken"), "own@gmail.com", "secret1"))
	assertEqual(t, "uid", linked.str("localId"), in.str("localId"))
	user := lookupUser(t, x.authProject, linked.str("idToken"))
	assertEqual(t, "email still verified", user["emailVerified"], any(true))
	assertEqual(t, "providers", len(user["providerUserInfo"].([]any)), 2)
	ok(t, x.call(itk+"accounts:signInWithPassword", map[string]any{"email": "own@gmail.com", "password": "secret1"}))
	authErr(t, link(linked.str("idToken"), "own@gmail.com", "secret2"), "PROVIDER_ALREADY_LINKED")

	ok(t, x.call(itk+"accounts:update", map[string]any{"idToken": linked.str("idToken"), "deleteProvider": []string{"password"}}))
	ok(t, link(linked.str("idToken"), "own@gmail.com", "secret3"))

	// Without a token, with another user's, or with one that is not valid, the address is taken.
	other := ok(t, x.call(itk+"accounts:signUp", map[string]any{"email": "other@gmail.com", "password": "secret1"}))
	if _, err := x.env.Pool.Exec(context.Background(), `DELETE FROM auth.user_passwords WHERE uid = $1`, other.str("localId")); err != nil {
		t.Fatal(err)
	}
	for _, idToken := range []string{"", "garbage", other.str("idToken")} {
		authErr(t, link(idToken, "own@gmail.com", "secret4"), "EMAIL_EXISTS")
	}
}
