package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// A page nobody can see answers from what the daemon holds of GitHub and starts no gh run, so a
// tab forgotten in the background doesn't spend the person's allowance. A page someone can see, and
// the desktop app's even with its window hidden, still start one when the last is old (#1378).
func TestAHiddenPageStartsNoGitHubListing(t *testing.T) {
	for _, cache := range []string{"empty", "full"} {
		t.Run(cache, func(t *testing.T) {
			var prRuns, eventRuns atomic.Int32
			s := NewWithGitHub(newFake(), testToken,
				func(context.Context) (map[string]PR, error) {
					prRuns.Add(1)
					return map[string]PR{"web-page": {Number: 1, URL: "https://github.com/o/r/pull/1"}}, nil
				},
				func(context.Context) ([]GitHubEvent, error) {
					eventRuns.Add(1)
					return []GitHubEvent{{ID: "gh-pr-1-opened", Kind: GHPullRequest, What: GHOpened, Number: 1, Title: "One"}}, nil
				})
			defer s.Close()
			srv := httptest.NewServer(s)
			defer srv.Close()

			// call polls as the page does, once for the state and once for the activity, and returns
			// what GitHub's listings showed in them, after any listing the calls started has ended.
			call := func(headers ...string) (prs int, events int) {
				t.Helper()
				for _, path := range []string{"/api/state", "/api/activity"} {
					req, err := http.NewRequest("GET", srv.URL+path, nil)
					if err != nil {
						t.Fatal(err)
					}
					req.Header.Set("Authorization", "Bearer "+testToken)
					for _, h := range headers {
						req.Header.Set(h, "1")
					}
					resp, err := srv.Client().Do(req)
					if err != nil {
						t.Fatal(err)
					}
					if resp.StatusCode != http.StatusOK {
						t.Fatalf("GET %s: %d", path, resp.StatusCode)
					}
					if path == "/api/state" {
						prs = len(decode[stateResponse](t, resp).PRs)
					} else {
						events = len(decode[activityResponse](t, resp).GitHub)
					}
					resp.Body.Close()
				}
				s.prs.wg.Wait() // a listing a call started is registered before the call answers
				s.gh.wg.Wait()
				return prs, events
			}
			expire := func() {
				s.prs.mu.Lock()
				s.prs.fetched = time.Now().Add(-2 * prTTL)
				s.prs.mu.Unlock()
				s.gh.mu.Lock()
				s.gh.fetched = time.Now().Add(-2 * ghTTL)
				s.gh.mu.Unlock()
			}
			runs := func(wantPR, wantEvents int32, what string) {
				t.Helper()
				if p, e := prRuns.Load(), eventRuns.Load(); p != wantPR || e != wantEvents {
					t.Errorf("%s: gh listed %d times for PRs and %d for events, want %d and %d", what, p, e, wantPR, wantEvents)
				}
			}

			wantShown := 0
			if cache == "full" {
				call()
				call() // the listings that call started have ended, so the second shows them
				expire()
				wantShown = 1
				runs(1, 1, "priming the cache")
			}
			base := prRuns.Load()

			if prs, events := call("X-Page-Hidden"); prs != wantShown || events != wantShown {
				t.Errorf("a hidden page's poll showed %d PRs and %d events, want %d of each: what is cached", prs, events, wantShown)
			}
			runs(base, base, "a hidden page's poll")

			call() // someone looks at the tab: its first poll starts the listings...
			runs(base+1, base+1, "the page seen again")
			if prs, events := call(); prs != 1 || events != 1 {
				t.Errorf("a visible page's next poll showed %d PRs and %d events, want 1 of each", prs, events)
			}

			expire()
			call("X-Page-App", "X-Page-Hidden")
			runs(base+2, base+2, "the desktop app's page, hidden")
		})
	}
}
