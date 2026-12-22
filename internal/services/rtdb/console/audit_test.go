package console

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/arumadev/aruma/internal/platform/authn"
)

// TestAudit: a write is recorded after it took effect, with its path in canonical form and at
// most maxAuditPaths of an update's; a log that fails says the change was made.
func TestAudit(t *testing.T) {
	var got []string
	var fail error
	h := mountAudit(t, newService(t), func(_ context.Context, _ *authn.Principal, project int64, action, target string, details map[string]any) error {
		b, _ := json.Marshal(details)
		got = append(got, fmt.Sprintf("%d %s %s %s", project, action, target, b))
		return fail
	})
	last := func(want string) {
		t.Helper()
		if len(got) != 1 || got[0] != want {
			t.Errorf("recorded %q, want %q", got, want)
		}
		got = nil
	}
	call(t, h, "amal", "PUT", data("a/b/"), map[string]any{"value": 1})
	last("482915736204 rtdb.data.set /a/b null")

	many := map[string]any{}
	for i := range 30 {
		many[fmt.Sprintf("k%02d", i)] = i
	}
	call(t, h, "amal", "PATCH", data(""), map[string]any{"value": many})
	if len(got) != 1 {
		t.Fatalf("recorded %q", got)
	}
	var d struct {
		Count int
		Paths []string
	}
	if err := json.Unmarshal([]byte(got[0][len("482915736204 rtdb.data.update / "):]), &d); err != nil || d.Count != 30 || len(d.Paths) != maxAuditPaths {
		t.Errorf("a large update: %s, %v", got[0], err)
	}
	got = nil

	call(t, h, "badr", "DELETE", data("a"), nil)
	call(t, h, "amal", "PUT", data("a.b"), map[string]any{"value": 1})
	call(t, h, "amal", "PUT", base+"/rules", map[string]any{"rules": "{"})
	if len(got) != 0 {
		t.Errorf("refused writes were recorded: %q", got)
	}

	fail = errors.New("no log")
	r := call(t, h, "amal", "DELETE", data("a"), nil)
	if r.code != 500 || r.json["error"].(map[string]any)["message"] != "The change was made, but the audit log did not record it." {
		t.Errorf("a log that fails: %d %s", r.code, r.body)
	}
	if r := call(t, h, "amal", "GET", data("a"), nil); r.json["exists"] != false {
		t.Errorf("the delete did not stand: %s", r.body)
	}
}
