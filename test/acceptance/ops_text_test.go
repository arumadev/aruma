package acceptance

import (
	"testing"
)

// Text Postgres cannot store is the caller's mistake, not a server error.
func TestUnstorableTextIsRefused(t *testing.T) {
	e := newEnv(t, nil)
	c := e.owner()
	c.mustOK(c.do("POST", "/console/v1/projects", map[string]any{"projectId": "text-app", "displayName": "Text"}))
	const p, nul = "/console/v1/projects/text-app", "a\x00b"
	for _, r := range []struct {
		method, path string
		body         any
	}{
		{"POST", "/console/v1/auth:login", map[string]any{"email": nul, "password": "x"}},
		{"PATCH", "/console/v1/me", map[string]any{"displayName": nul}},
		{"POST", "/console/v1/projects", map[string]any{"projectId": "text-app-2", "displayName": nul}},
		{"POST", p + "/apps", map[string]any{"platform": "WEB", "displayName": nul}},
		{"POST", p + "/apiKeys", map[string]any{"restrictions": map[string]any{"apiTargets": []any{map[string]any{"service": nul}}}}},
		{"GET", p + "/apps/%ff", nil},
		{"GET", p + "/apps?pageToken=_w", nil}, // the byte 0xff
	} {
		if got := c.do(r.method, r.path, r.body); got.Status != 400 {
			t.Errorf("%s %s: %d %v, want 400", r.method, r.path, got.Status, got.errStatus())
		}
	}
}
