package acceptance

import (
	"fmt"
	"testing"

	documents "github.com/arumadev/aruma/internal/services/documents/core"
)

// The three rules editors of the dashboard: two people who loaded the same rules cannot replace
// each other's work unseen. A publish that names the rules it was edited from is ABORTED, and
// changes nothing, once others are published; of several at once exactly one succeeds. A publish
// that names none stays unconditional, as the CLI and firebase deploy are.
func TestRulesPublishConflict(t *testing.T) {
	settings := map[string]string{"ARUMA_DOCUMENTS_ENABLED": "true", "ARUMA_STORAGE_ENABLED": "true", "ARUMA_STORAGE_DATA_DIR": t.TempDir()}
	e := rtdbEnv(t, true, settings)
	if err := e.App.Documents.Boot(t.Context(), documents.InstanceOptions{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.App.Documents.Close)
	c := e.owner()
	c.project("chat-app")
	const project = "/console/v1/projects/chat-app"

	firestore := func(n int) string {
		return fmt.Sprintf("rules_version = '2';\nservice cloud.firestore {\n  match /databases/{database}/documents {\n    match /c%d/{id} { allow read: if true; }\n  }\n}\n", n)
	}
	storage := func(n int) string {
		return fmt.Sprintf("rules_version = '2';\nservice firebase.storage {\n  match /b/{bucket}/o {\n    match /c%d/{id} { allow read: if true; }\n  }\n}\n", n)
	}
	rtdb := func(n int) string { return fmt.Sprintf(`{"rules": {"c%d": {".read": true}}}`, n) }
	for _, ed := range []struct {
		name, path, text, version string
		source                    func(n int) string
	}{
		{"Realtime Database", "/database/rules", "rules", "etag", rtdb},
		{"Storage", "/storage/rules", "source", "rulesetName", storage},
		{"Document Database", "/documents/rules", "source", "rulesetName", firestore},
	} {
		t.Run(ed.name, func(t *testing.T) {
			load := func() (text, version string) {
				t.Helper()
				r := c.mustOK(c.do("GET", project+ed.path, nil))
				v, present := r.JSON[ed.version].(string)
				if !present {
					t.Fatalf("no %s: %s", ed.version, r.Body)
				}
				return r.str(ed.text), v
			}
			publish := func(n int, version any) *Response {
				body := map[string]any{ed.text: ed.source(n)}
				if version != nil {
					body[ed.version] = version
				}
				return c.do("PUT", project+ed.path, body)
			}
			trace := func() string {
				t.Helper()
				var rulesets, entries int
				if err := e.Pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM control.rulesets), (SELECT count(*) FROM control.audit_log)`).Scan(&rulesets, &entries); err != nil {
					t.Fatal(err)
				}
				return fmt.Sprintf("%d rulesets, %d audit entries", rulesets, entries)
			}

			// Two tabs load the project's first rules; A publishes, B is told.
			_, first := load()
			a := c.mustOK(publish(1, first))
			before := trace()
			expect(t, publish(2, first), 409, "ABORTED")
			if text, v := load(); text != ed.source(1) || v != a.str(ed.version) {
				t.Errorf("after the refused publish: %q %q", text, v)
			}
			if after := trace(); after != before {
				t.Errorf("the refused publish left something: %s, then %s", before, after)
			}
			// B looks at the current rules and publishes over them knowingly.
			_, now := load()
			b := c.mustOK(publish(2, now))
			// The publish's own answer names what the next one replaces.
			c.mustOK(publish(3, b.str(ed.version)))

			// Without the field nothing is compared.
			c.mustOK(publish(4, nil))
			expect(t, publish(5, b.str(ed.version)), 409, "ABORTED")

			// At once, from the same rules: one wins, and its rules are the ones published.
			for round := range 5 {
				_, v := load()
				n := 10 * (round + 1)
				rs := requestsAtOnce(8, func(i int) *Response { return publish(n+i, v) })
				if got := statuses(rs); got[200] != 1 || got[409] != 7 {
					t.Fatalf("eight publishes at once: %v, want one 200 and seven 409", got)
				}
				for i, r := range rs {
					if text, _ := load(); r.Status == 200 && text != ed.source(n+i) {
						t.Errorf("published rules: %q, want the winner's %q", text, ed.source(n+i))
					}
				}
			}

			// Beside unconditional publishes, only the conditional one can be refused.
			_, v := load()
			rs := requestsAtOnce(6, func(i int) *Response {
				if i == 0 {
					return publish(100, v)
				}
				return publish(100+i, nil)
			})
			if got := statuses(rs); got[200]+got[409] != 6 || got[200] < 5 {
				t.Errorf("one conditional publish beside five unconditional: %v", got)
			}
		})
	}
}
