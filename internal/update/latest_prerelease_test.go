package update

import (
	"context"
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
// every checkGap.
func TestLatestReleaseWithAPrereleaseTagIsNotDownloaded(t *testing.T) {
	global(t)
	gitDir := repo(t)
	srv := releases(t, "v1.2.5-rc.1", nil) // /latest carries no prerelease flag
	var downloads atomic.Int32
	inner := srv.Config.Handler
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/binary/") || strings.HasPrefix(r.URL.Path, "/sums/") {
			downloads.Add(1)
		}
		inner.ServeHTTP(w, r)
	})
	was := checkGap
	checkGap = 100 * time.Millisecond
	t.Cleanup(func() { checkGap = was })
	exe := filepath.Join(t.TempDir(), "mur")
	os.WriteFile(exe, []byte("old"), 0o755)
	restarted := false
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	Run(ctx, Options{Version: "1.2.3", GitDir: gitDir, Executable: exe, URL: srv.URL, OS: "linux", Arch: "amd64", Client: srv.Client(),
		Getenv: noEnv, Every: time.Hour}, func() { restarted = true })
	if n := downloads.Load(); n != 0 {
		t.Errorf("downloaded a release with a prerelease tag %d times, want none", n)
	}
	if b, _ := os.ReadFile(exe); string(b) != "old" || restarted {
		t.Errorf("binary is %q, restarted %v: want it left alone", b, restarted)
	}
}
