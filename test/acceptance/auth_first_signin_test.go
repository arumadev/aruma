package acceptance

import (
	"sync"
	"testing"
)

// together sends n requests at once and returns their answers.
func together(n int, request func() *Response) []*Response {
	out := make([]*Response, n)
	var wg sync.WaitGroup
	for i := range out {
		wg.Go(func() { out[i] = request() })
	}
	wg.Wait()
	return out
}

// A user's first sign-in sent several times at once (tabs opening together, a retry) signs in
// every time, to one account that is new once.
func TestAuthFirstSignInAtOnce(t *testing.T) {
	check := func(t *testing.T, rs []*Response) {
		t.Helper()
		created := 0
		for _, r := range rs {
			ok(t, r)
			if r.JSON["isNewUser"] == true {
				created++
			}
			assertEqual(t, "account", r.JSON["localId"], rs[0].JSON["localId"])
		}
		assertEqual(t, "new users", created, 1)
	}
	t.Run("custom token", func(t *testing.T) {
		e := newEnv(t, nil)
		p := e.authProject("chat-app")
		_, key := p.owner.serviceAccountKey("chat-app", "backend")
		for _, uid := range []string{"a", "b", "c", "d", "e"} {
			token := customToken(t, key, uid, nil, nil)
			check(t, together(8, func() *Response {
				return p.call(itk+"accounts:signInWithCustomToken", map[string]any{"token": token})
			}))
		}
	})
	t.Run("google", func(t *testing.T) {
		x := newIdPEnv(t)
		for _, name := range []string{"a", "b", "c", "d", "e"} {
			token := x.google.idToken(googleClient, googleClaims("g-"+name, name+"@gmail.com", true))
			check(t, together(8, func() *Response { return x.direct("google.com", token, "", "") }))
		}
	})
}
