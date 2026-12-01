package update

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A stopped updater looks on its own hourly schedule and on nothing else: neither a check a person
// asks for (a changed setting) nor another daemon's write to the machine's shared answers brings a
// lookup sooner. Each is a `stopped == nil` guard in Run (Opus's review of #1346, which found that
// no test failed with either taken out).
func TestAStoppedUpdaterLooksOnlyOnItsSchedule(t *testing.T) {
	for _, what := range []string{"a check asked for", "another daemon's answer"} {
		t.Run(what, func(t *testing.T) {
			global(t)
			was, wasGap := osFiles, checkGap
			t.Cleanup(func() { osFiles, checkGap = was, wasGap })
			osFiles = files{rename: func(_, _ string) error { return errNoLink }, link: os.Link}
			checkGap = 20 * time.Millisecond // what an unguarded check or write would wait

			var srv *httptest.Server
			srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/latest":
					fmt.Fprintf(w, `{"tag_name":"v1.2.4","assets":[{"name":"mur-linux-amd64","browser_download_url":%q},{"name":"SHA256SUMS","browser_download_url":%q}]}`,
						srv.URL+"/binary", srv.URL+"/sums")
				case "/binary":
					fmt.Fprint(w, "new")
				case "/sums":
					fmt.Fprintf(w, "%x  mur-linux-amd64\n", sha256.Sum256([]byte("new")))
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()
			shared := t.TempDir()
			path := filepath.Join(t.TempDir(), "mur")
			if err := os.WriteFile(path, []byte("old"), 0o755); err != nil {
				t.Fatal(err)
			}
			check := make(chan struct{}, 1)
			reports := make(chan Status, 64)
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			done := make(chan struct{})
			go func() {
				defer close(done)
				Run(ctx, Options{Version: "1.2.3", GitDir: repo(t), Executable: path, URL: srv.URL, OS: "linux", Arch: "amd64",
					Client: srv.Client(), Every: time.Hour, Watch: 10 * time.Millisecond, Check: check, Shared: shared,
					Getenv: func(string) string { return "" }, Report: func(s Status) { reports <- s }}, func() {})
			}()
			defer func() { cancel(); <-done }()
			for {
				select {
				case s := <-reports:
					if !s.Stopped || s.Latest == "" {
						continue
					}
				case <-ctx.Done():
					t.Fatal("the updater never stopped with the release found")
				}
				break
			}
			for len(reports) > 0 {
				<-reports
			}

			switch what {
			case "a check asked for":
				check <- struct{}{}
			default:
				p := filepath.Join(shared, sharedFile)
				b, err := os.ReadFile(p)
				if err != nil {
					t.Fatalf("no shared answers were written: %v", err)
				}
				var doc map[string]any
				if err := json.Unmarshal(b, &doc); err != nil {
					t.Fatal(err)
				}
				doc["seq"] = doc["seq"].(float64) + 1 // as another daemon's write
				if b, err = json.Marshal(doc); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(p, b, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			select {
			case s := <-reports:
				t.Errorf("a lookup came before the hour, after %s: %+v", what, s)
			case <-time.After(500 * time.Millisecond):
			}
		})
	}
}
