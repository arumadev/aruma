package acceptance

import (
	"fmt"
	"net/url"
	"sync"
	"testing"
)

// Several open codes of one user used at once: one wins, the others are used up. Locking the
// codes before the user made them deadlock, which answered 500 after a second.
func TestAuthCodesAtOnce(t *testing.T) {
	e := newEnv(t, nil)
	p := e.authProject("chat-app")
	pat := p.owner.pat()
	for i := range 4 {
		from := fmt.Sprintf("from%d@example.com", i)
		ok(t, p.call(itk+"accounts:signUp", map[string]any{"email": from, "password": "secret1"}))
		var codes []string
		for j := range 5 {
			c := e.client()
			c.header["Authorization"] = "Bearer " + pat
			r := ok(t, c.do("POST", itk+"projects/chat-app/accounts:sendOobCode", map[string]any{"requestType": "VERIFY_AND_CHANGE_EMAIL",
				"email": from, "newEmail": fmt.Sprintf("to%d-%d@example.com", i, j), "returnOobLink": true}))
			u, err := url.Parse(r.str("oobLink"))
			if err != nil {
				t.Fatal(err)
			}
			codes = append(codes, u.Query().Get("oobCode"))
		}
		out := make([]*Response, len(codes))
		var wg sync.WaitGroup
		for j, code := range codes {
			wg.Go(func() { out[j] = p.call(itk+"accounts:update", map[string]any{"oobCode": code}) })
		}
		wg.Wait()
		won := 0
		for _, r := range out {
			if r.Status == 200 {
				won++
				continue
			}
			authErr(t, r, "INVALID_OOB_CODE")
		}
		assertEqual(t, "codes that applied", won, 1)
	}
}
