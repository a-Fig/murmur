package update

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// GitHub's latest release has a prerelease's tag and no prerelease flag (edited by hand, #1374). A
// daemon on the stable channel downloads nothing, and checks again at its usual time rather than
// every checkGap. A daemon from before this recorded that release for the others: its record is no
// answer, and GitHub's replaces it.
func TestLatestReleaseWithAPrereleaseTagIsNotDownloaded(t *testing.T) {
	for _, recorded := range []bool{false, true} {
		name := "asked of GitHub"
		if recorded {
			name = "recorded by an older daemon"
		}
		t.Run(name, func(t *testing.T) {
			global(t)
			gitDir := repo(t)
			srv := releases(t, "v1.2.5-rc.1", nil) // /latest carries no prerelease flag
			var asks, downloads atomic.Int32
			inner := srv.Config.Handler
			srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.URL.Path == "/latest":
					asks.Add(1)
				case strings.HasPrefix(r.URL.Path, "/binary/"), strings.HasPrefix(r.URL.Path, "/sums/"):
					downloads.Add(1)
				}
				inner.ServeHTTP(w, r)
			})
			shared, key := t.TempDir(), srv.URL+" stable"
			if recorded {
				res, err := srv.Client().Get(srv.URL + "/latest")
				if err != nil {
					t.Fatal(err)
				}
				var rel release
				err = json.NewDecoder(res.Body).Decode(&rel)
				res.Body.Close()
				if err != nil || !recordedAssetsOK(srv.URL, &rel) {
					t.Fatalf("the release %+v can't be recorded: %v", rel, err)
				}
				writeAnswers(shared, answers{Answers: map[string]answer{key: {At: time.Now().Add(-time.Minute).UTC(), Release: &rel}}})
				asks.Store(0)
			}
			was := checkGap
			checkGap = 100 * time.Millisecond
			t.Cleanup(func() { checkGap = was })
			exe := filepath.Join(t.TempDir(), "mur")
			os.WriteFile(exe, []byte("old"), 0o755)
			restarted := false
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			Run(ctx, Options{Version: "1.2.3", GitDir: gitDir, Executable: exe, URL: srv.URL, OS: "linux", Arch: "amd64", Client: srv.Client(),
				Getenv: noEnv, Every: time.Hour, Shared: shared}, func() { restarted = true })
			if n := downloads.Load(); n != 0 {
				t.Errorf("made %d downloads for a release with a prerelease tag, want none", n)
			}
			if n := asks.Load(); n != 1 {
				t.Errorf("asked GitHub for the latest release %d times, want once", n)
			}
			if a, ok := readAnswers(shared).Answers[key]; !ok || a.Release != nil {
				t.Errorf("the record is %+v (there: %v), want no release", a, ok)
			}
			if b, _ := os.ReadFile(exe); string(b) != "old" || restarted {
				t.Errorf("binary is %q, restarted %v: want it left alone", b, restarted)
			}
		})
	}
}
