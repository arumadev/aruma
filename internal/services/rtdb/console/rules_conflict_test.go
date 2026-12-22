package console

import "testing"

// Rules are published only by the process that serves the databases: one that lost the instance
// lock would save rules the serving process never hears of, and compare an etag it cannot hold.
func TestRulesNotPublishedWithoutTheLock(t *testing.T) {
	svc := newService(t)
	h := mount(t, svc)
	before := call(t, h, "amal", "GET", base+"/rules", nil)
	svc.SetServing(false)
	for _, etag := range []any{nil, before.json["etag"]} {
		body := map[string]any{"rules": `{"rules": {".read": true}}`}
		if etag != nil {
			body["etag"] = etag
		}
		if r := call(t, h, "amal", "PUT", base+"/rules", body); r.status() != "UNAVAILABLE" {
			t.Errorf("etag %v: %d %s, want UNAVAILABLE", etag, r.code, r.body)
		}
	}
	svc.SetServing(true)
	if r := call(t, h, "amal", "GET", base+"/rules", nil); r.json["rules"] != before.json["rules"] {
		t.Errorf("rules after refused publishes: %s", r.body)
	}
}
