package acceptance

import (
	"fmt"
	"sync"
	"testing"
)

// requestsAtOnce runs n requests at once and returns their responses.
func requestsAtOnce(n int, f func(i int) *Response) []*Response {
	out := make([]*Response, n)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range out {
		wg.Go(func() {
			<-start
			out[i] = f(i)
		})
	}
	close(start)
	wg.Wait()
	return out
}

func statuses(rs []*Response) map[int]int {
	out := map[int]int{}
	for _, r := range rs {
		out[r.Status]++
	}
	return out
}

// Administrative writes on one project that arrive together (a double click, the CLI beside the
// dashboard) run one after the other: none fails with INTERNAL, and no limit is passed.
func TestConcurrentProjectWrites(t *testing.T) {
	e := newEnv(t, nil)
	c := e.owner()
	cli := e.withBearer(c.pat())
	cli.mustOK(cli.do("POST", "/console/v1/projects", map[string]any{"projectId": "race-app", "displayName": "Race"}))
	const p = "/console/v1/projects/race-app"

	for _, platform := range []string{"WEB", "ANDROID", "IOS"} {
		got := statuses(requestsAtOnce(6, func(i int) *Response {
			in := map[string]any{"platform": platform}
			switch platform {
			case "ANDROID":
				in["packageName"] = fmt.Sprintf("com.example.a%d", i)
			case "IOS":
				in["bundleId"] = fmt.Sprintf("com.example.a%d", i)
			}
			return cli.do("POST", p+"/apps", in)
		}))
		if got[200] != 6 {
			t.Errorf("six first %s apps at once: %v, want six 200", platform, got)
		}
	}
	keys := cli.mustOK(cli.do("GET", p+"/apiKeys", nil)).list("keys")
	if len(keys) != 3 {
		t.Errorf("%d API keys, want one per platform", len(keys))
	}
	if got := statuses(requestsAtOnce(4, func(int) *Response {
		return cli.do("POST", p+"/apiKeys/"+keys[0]["uid"].(string)+":rotate", nil)
	})); got[200] != 4 {
		t.Errorf("four rotations at once: %v", got)
	}

	sa := cli.mustOK(cli.do("POST", p+"/serviceAccounts", map[string]any{"accountId": "sa-one"})).str("id")
	if got := statuses(requestsAtOnce(16, func(int) *Response {
		return cli.do("POST", p+"/serviceAccounts/"+sa+"/keys", nil)
	})); got[200] != 10 || got[400] != 6 {
		t.Errorf("sixteen service account keys at once: %v, want ten 200 and six 400", got)
	}

	// Without an etag a PATCH is unconditional.
	if got := statuses(requestsAtOnce(6, func(i int) *Response {
		return cli.do("PATCH", p, map[string]any{"displayName": fmt.Sprintf("Race %d", i)})
	})); got[200] != 6 {
		t.Errorf("six unconditional updates at once: %v, want six 200", got)
	}
	if got := statuses(requestsAtOnce(6, func(int) *Response {
		return cli.do("POST", p+":delete", map[string]any{"confirmProjectId": "race-app"})
	})); got[200] != 1 || got[500] != 0 {
		t.Errorf("six deletions at once: %v, want one 200 and no 500", got)
	}
	for _, r := range requestsAtOnce(6, func(int) *Response { return cli.do("POST", p+":restore", nil) }) {
		if r.Status != 200 && r.str("error", "message") != "The project is not deleted." {
			t.Errorf("a restore that lost the race: %d %s", r.Status, r.str("error", "message"))
		}
	}
}
