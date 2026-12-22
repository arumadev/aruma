package acceptance

import (
	"encoding/base64"
	"strings"
	"testing"
)

// Text Postgres cannot hold (NUL, a lone surrogate in jsonb) is the caller's error, never a
// server error that shows the database's words, and claims within 1000 bytes are always stored.
func TestAuthUnstorableInput(t *testing.T) {
	e := newEnv(t, nil)
	p := e.authProject("chat-app")
	_, key := p.owner.serviceAccountKey("chat-app", "backend")
	admin := e.client()
	admin.header["Authorization"] = "Bearer " + p.owner.pat()
	accounts := itk + "projects/chat-app/accounts"
	nul := "a\x00b"

	up := ok(t, p.call(itk+"accounts:signUp", map[string]any{"email": "a@example.com", "password": "secret1"}))
	uid := up.str("localId")
	authErr(t, p.call(itk+"accounts:signUp", map[string]any{"email": "b@example.com", "password": "secret1", "displayName": nul}), "INVALID_DISPLAY_NAME")
	authErr(t, p.call(itk+"accounts:update", map[string]any{"idToken": up.str("idToken"), "displayName": nul}), "INVALID_DISPLAY_NAME")
	authErr(t, p.call(itk+"accounts:update", map[string]any{"idToken": up.str("idToken"), "photoUrl": nul}), "INVALID_PHOTO_URL")
	authErr(t, p.call(itk+"accounts:signInWithCustomToken", map[string]any{"token": customToken(t, key, nul, nil, nil)}), "INVALID_CUSTOM_TOKEN")
	authErr(t, p.call(itk+"accounts:signInWithCustomToken", map[string]any{"token": customToken(t, key, "c", map[string]any{"x": nul}, nil)}), "INVALID_CLAIMS")
	authErr(t, admin.do("POST", accounts, map[string]any{"localId": nul}), "INVALID_LOCAL_ID")
	authErr(t, admin.do("POST", accounts+":update", map[string]any{"localId": nul, "displayName": "x"}), "USER_NOT_FOUND")
	authErr(t, admin.do("POST", accounts+":delete", map[string]any{"localId": nul}), "USER_NOT_FOUND")
	authErr(t, admin.do("GET", accounts+":batchGet?nextPageToken=a%00b", nil), "INVALID_PAGE_SELECTION")
	authErr(t, admin.do("GET", accounts+":batchGet?nextPageToken=%ff", nil), "INVALID_PAGE_SELECTION")
	found := ok(t, admin.do("POST", accounts+":lookup", map[string]any{"localId": []string{nul, uid}, "email": []string{nul}}))
	assertEqual(t, "users found", len(found.list("users")), 1)
	batch := ok(t, admin.do("POST", accounts+":batchDelete", map[string]any{"localIds": []string{nul}, "force": true}))
	assertEqual(t, "batch error", batch.list("errors")[0]["message"], any("INVALID_LOCAL_ID"))

	// Linking a password bounds the display name as signing up does.
	anon := ok(t, p.call(itk+"accounts:signInWithCustomToken", map[string]any{"token": customToken(t, key, "link", nil, nil)}))
	authErr(t, p.call(itk+"accounts:signUp", map[string]any{"idToken": anon.str("idToken"), "email": "l@example.com", "password": "secret1",
		"displayName": strings.Repeat("x", 257)}), "INVALID_DISPLAY_NAME")

	set := func(claims string) *Response {
		return admin.do("POST", accounts+":update", map[string]any{"localId": uid, "customAttributes": claims})
	}
	authErr(t, set(`{"a":"\u0000"}`), "INVALID_CLAIMS")
	authErr(t, set(`{"\u0000":[1]}`), "INVALID_CLAIMS")
	authErr(t, set(`{"a":"`+strings.Repeat("x", 993)+`"}`), "CLAIMS_TOO_LARGE")
	for _, claims := range []string{
		`{"a":"` + strings.Repeat("x", 992) + `"}`,                           // 1000 bytes, 1001 as jsonb writes them
		`{"a":[` + strings.TrimSuffix(strings.Repeat("0,", 490), ",") + `]}`, // 986, and 1476
		`{"a":1e300,"b":1e300,"c":1e300,"d":1e300}`,
		`{"a":"\ud800"}`, `{"big":9007199254740993}`,
	} {
		ok(t, set(claims))
	}
	in := ok(t, p.call(itk+"accounts:signInWithPassword", map[string]any{"email": "a@example.com", "password": "secret1"}))
	if raw, err := base64.RawURLEncoding.DecodeString(strings.Split(in.str("idToken"), ".")[1]); err != nil || !strings.Contains(string(raw), `"big":9007199254740993`) {
		t.Error("a claim's number lost its precision")
	}
}
