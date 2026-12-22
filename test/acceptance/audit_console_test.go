package acceptance

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"strings"
	"testing"
)

// Every change the dashboard makes to Auth and the Realtime Database lands in the project's
// audit log with its target, by the owner, and without any value: no password, secret, claim or
// data. The same changes through the Admin SDKs' API are not recorded.
func TestAuditLogAuthAndRTDB(t *testing.T) {
	e := rtdbEnv(t, true, map[string]string{"ARUMA_MAIL_DEV_MAILBOX": "true"})
	p := e.adminProject("chat-app")
	c := p.owner
	const auth = "/console/v1/projects/chat-app/auth"
	uid := p.signUp("sara@example.com", "secret1").str("localId")

	entries := func(size int) []map[string]any {
		t.Helper()
		return c.mustOK(c.do("GET", fmt.Sprintf("/console/v1/projects/chat-app/auditLog?pageSize=%d", size), nil)).list("entries")
	}
	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, _ := x509.MarshalPKCS8PrivateKey(ecKey)
	appleKey := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	before := len(entries(200))
	steps := []struct {
		method, path string
		body         map[string]any
		want         []string // "action target details", oldest first
	}{
		{"POST", auth + "/users", map[string]any{"uid": "u-new", "email": "new@example.com", "password": "hunter2-pass"},
			[]string{`auth.user.create u-new {"fields":["email","password"]}`}},
		{"PATCH", auth + "/users/" + uid, map[string]any{"displayName": "hunter2-name", "password": "hunter2-other"},
			[]string{`auth.user.update ` + uid + ` {"fields":["password","displayName"]}`}},
		{"PATCH", auth + "/users/" + uid, map[string]any{"customClaims": `{"role":"hunter2-claim"}`},
			[]string{`auth.user.claims.update ` + uid + ` {}`}},
		{"PATCH", auth + "/users/" + uid, map[string]any{"disabled": true},
			[]string{`auth.user.disable ` + uid + ` {}`}},
		{"PATCH", auth + "/users/" + uid, map[string]any{"disabled": false, "customClaims": "", "photoUrl": "https://hunter2.example/p.png"},
			[]string{`auth.user.enable ` + uid + ` {}`, `auth.user.claims.update ` + uid + ` {}`, `auth.user.update ` + uid + ` {"fields":["photoUrl"]}`}},
		{"POST", auth + "/users/" + uid + ":revokeSessions", nil, []string{`auth.user.revoke_sessions ` + uid + ` {}`}},
		{"POST", auth + "/users/" + uid + ":sendPasswordReset", map[string]any{"language": "en"}, []string{`auth.user.password_reset ` + uid + ` {}`}},
		{"DELETE", auth + "/mailbox", nil, []string{`auth.mailbox.clear mailbox {}`}},
		{"DELETE", auth + "/users/u-new", nil, []string{`auth.user.delete u-new {}`}},
		{"PATCH", auth + "/config", map[string]any{"anonymousEnabled": true, "passwordMinLength": 8},
			[]string{`auth.config.update config {"fields":["anonymousEnabled","passwordMinLength"]}`}},
		{"PUT", auth + "/templates/PASSWORD_RESET/en", map[string]any{"subject": "hunter2-subject", "body": "%LINK% hunter2"},
			[]string{`auth.template.update PASSWORD_RESET/en {}`}},
		{"DELETE", auth + "/templates/PASSWORD_RESET/en", nil, []string{`auth.template.reset PASSWORD_RESET/en {}`}},
		{"PATCH", auth + "/smtp", map[string]any{"host": "smtp.example.com", "password": "hunter2-smtp", "passwordSet": false},
			[]string{`auth.smtp.update smtp {"fields":["host","password"]}`}},
		{"PATCH", auth + "/providers/google.com", map[string]any{"enabled": true, "clientId": "id", "clientSecret": "hunter2-google"},
			[]string{`auth.provider.update google.com {"fields":["enabled","clientId","clientSecret"]}`}},
		{"PATCH", auth + "/providers/apple.com", map[string]any{"privateKey": appleKey},
			[]string{`auth.provider.update apple.com {"fields":["privateKey"]}`}},
		{"POST", auth + "/signingKeys:rotate", map[string]any{"purpose": "id_token"}, []string{`auth.signing_key.rotate id_token {}`}},
		{"POST", auth + "/signingKeys:rotate", map[string]any{"purpose": "session_cookie", "emergency": true},
			[]string{`auth.signing_key.rotate_emergency session_cookie {}`}},
		{"PUT", consoleDB("chat-app") + "/rules", map[string]any{"rules": `{"rules": {".read": "auth.uid == 'hunter2'"}}`},
			[]string{`rtdb.rules.publish chat-app-default-rtdb {}`}},
		{"PUT", consoleData("chat-app", "rooms/r1"), map[string]any{"value": map[string]any{"title": "hunter2-data"}},
			[]string{`rtdb.data.set /rooms/r1 {}`}},
		{"PATCH", consoleData("chat-app", "/rooms"), map[string]any{"value": map[string]any{"r2": "hunter2-data", "r1/n": 2}},
			[]string{`rtdb.data.update /rooms {"count":2,"paths":["r1/n","r2"]}`}},
		{"PUT", consoleData("chat-app", "/rooms/r1"), map[string]any{"value": nil}, []string{`rtdb.data.delete /rooms/r1 {}`}},
		{"DELETE", consoleData("chat-app", "/"), nil, []string{`rtdb.data.delete / {}`}},
		// Nothing changed, nothing recorded.
		{"PATCH", auth + "/users/" + uid, map[string]any{}, nil},
		{"PATCH", auth + "/config", map[string]any{}, nil},
	}
	for _, s := range steps {
		if r := c.do(s.method, s.path, s.body); r.Status != 200 && r.Status != 204 {
			t.Fatalf("%s %s: %d %s", s.method, s.path, r.Status, r.Body)
		}
		all := entries(200)
		n := len(all) - before
		if n != len(s.want) {
			t.Errorf("%s %s recorded %d entries, want %v", s.method, s.path, n, s.want)
			before = len(all)
			continue
		}
		for i, want := range s.want {
			en := all[n-1-i]
			details, _ := json.Marshal(en["details"])
			if got := fmt.Sprintf("%v %v %s", en["action"], en["target"], details); got != want {
				t.Errorf("%s %s recorded %s, want %s", s.method, s.path, got, want)
			}
			if en["actorType"] != "account" || en["actorId"] == "" || en["ip"] == "" {
				t.Errorf("%s: who and from where: %v", want, en)
			}
		}
		before = len(all)
	}

	// Refused changes are not recorded.
	expect(t, c.do("PATCH", auth+"/users/nobody", map[string]any{"disabled": true}), 404, "NOT_FOUND")
	expect(t, c.do("PATCH", auth+"/smtp", map[string]any{"port": 99999999}), 400, "INVALID_ARGUMENT")
	expect(t, c.do("PUT", consoleDB("chat-app")+"/rules", map[string]any{"rules": "{"}), 400, "INVALID_ARGUMENT")
	expect(t, c.do("PUT", consoleData("chat-app", "/a.b"), map[string]any{"value": 1}), 400, "INVALID_ARGUMENT")
	// Nor are the Admin SDKs' changes, which belong to the owner's own servers.
	ok(t, p.admin(p.sa, "accounts:update", map[string]any{"localId": uid, "disableUser": true}))
	all := entries(200)
	if len(all) != before {
		t.Errorf("%d entries more after refused changes and an Admin SDK's", len(all)-before)
	}

	raw, _ := json.Marshal(all)
	for _, secret := range []string{"hunter2", "PRIVATE KEY", "oobCode"} {
		if strings.Contains(string(raw), secret) {
			t.Errorf("the audit log holds %q: %s", secret, raw)
		}
	}
}
