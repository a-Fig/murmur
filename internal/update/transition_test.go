package update

import (
	"context"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Updates turned off while a release downloads: the release isn't installed. The setting is read
// again just before the swap, not only before the download (#1197). Update now is the exception,
// since it is a person asking for that one install with updates off.
func TestOffDuringADownload(t *testing.T) {
	path := global(t)
	gitDir := repo(t)
	srv := releases(t, "v1.2.4", nil)
	inner := srv.Config.Handler
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/binary/") {
			gitConfig(t, "--file", path, "murmur.update", "false")
		}
		inner.ServeHTTP(w, r)
	})
	exe := filepath.Join(t.TempDir(), "mur")
	os.WriteFile(exe, []byte("old"), 0o755)
	var reports []Status
	restarted := false
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	Run(ctx, Options{Version: "1.2.3", GitDir: gitDir, Executable: exe, URL: srv.URL, OS: "linux", Arch: "amd64", Client: srv.Client(),
		Getenv: noEnv, Every: time.Hour, Report: func(s Status) {
			reports = append(reports, s)
			cancel()
		}}, func() { restarted = true })
	if b, _ := os.ReadFile(exe); string(b) != "old" || restarted {
		t.Fatalf("installed %q over updates turned off, restarted %v", b, restarted)
	}
	if len(reports) != 1 || !reports[0].Off || reports[0].Failed || reports[0].Installed || reports[0].Latest != "1.2.4" {
		t.Fatalf("reports %+v", reports)
	}

	// Update now, asked with updates off, goes ahead though the setting is read again.
	o := Options{Version: "1.2.3", GitDir: gitDir, Executable: exe, URL: srv.URL, OS: "linux", Arch: "amd64", Client: srv.Client(), Getenv: noEnv}
	o.Log = log.New(io.Discard, "", 0)
	original, _ := Identity(exe)
	done, _, _, err := installFrom(context.Background(), o, original, "1.2.4")
	if b, _ := os.ReadFile(exe); err != nil || !done || string(b) != "binary v1.2.4" {
		t.Fatalf("Update now: done %v, err %v, binary %q", done, err, b)
	}
}

// The channel changed to stable while a nightly downloads: the nightly isn't installed, and a
// check soon after takes what the stable channel has. Update now, asked for the nightly the page
// showed before the change, isn't installed either: the channel is read again for it too.
func TestStableDuringANightlyDownload(t *testing.T) {
	for _, asked := range []string{"", "1.2.5-nightly.20261108"} {
		t.Run("asked "+asked, func(t *testing.T) {
			path := global(t)
			gitDir := repo(t)
			gitConfig(t, "--file", path, "murmur.channel", "prerelease")
			srv := releases(t, "v1.2.4", []rel{{"v1.2.5-nightly.20261108", true}, {"v1.2.4", false}})
			inner := srv.Config.Handler
			srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasPrefix(r.URL.Path, "/binary/") {
					exec.Command("git", "config", "--file", path, "--unset-all", "murmur.channel").Run()
				}
				inner.ServeHTTP(w, r)
			})
			exe := filepath.Join(t.TempDir(), "mur")
			os.WriteFile(exe, []byte("old"), 0o755)
			original, _ := Identity(exe)
			o := Options{Version: "1.2.3", GitDir: gitDir, Executable: exe, URL: srv.URL, OS: "linux", Arch: "amd64", Client: srv.Client(), Getenv: noEnv, Log: log.New(io.Discard, "", 0)}
			done, _, _, err := installFrom(context.Background(), o, original, asked)
			if b, _ := os.ReadFile(exe); done || string(b) != "old" {
				t.Fatalf("installed %q after the change to stable (err %v)", b, err)
			}
			if asked != "" && (err == nil || !strings.Contains(err.Error(), "stable")) {
				t.Errorf("Update now's answer: %v", err)
			}
			if asked == "" && err != nil && !errors.Is(err, errNotAsked) {
				t.Errorf("err %v", err)
			}
		})
	}
}
