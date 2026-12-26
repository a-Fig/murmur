package update

import (
	"context"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// An updater that picked a nightly before a return to stable from that very nightly, made in
// another install, doesn't install it once the download is done (#1212). The check before the
// swap compared the hold with the version running, so the nightly went in. Update now, asked for the nightly the page showed, is refused
// too.
func TestHoldIsReadAgainstTheDownload(t *testing.T) {
	const nightly = "1.2.5-nightly.20261108"
	for _, asked := range []string{"", nightly} {
		t.Run("asked "+asked, func(t *testing.T) {
			path := global(t)
			gitDir := repo(t)
			gitConfig(t, "--file", path, "murmur.channel", "prerelease")
			srv := releases(t, "v1.2.4", []rel{{"v" + nightly, true}, {"v1.2.4", false}})
			inner := srv.Config.Handler
			srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasPrefix(r.URL.Path, "/binary/") {
					if _, err := Back(r.Context(), noEnv, gitDir, nightly); err != nil {
						t.Error(err)
					}
				}
				inner.ServeHTTP(w, r)
			})
			exe := filepath.Join(t.TempDir(), "mur")
			os.WriteFile(exe, []byte("old"), 0o755)
			original, _ := Identity(exe)
			o := Options{Version: "1.2.4", GitDir: gitDir, Executable: exe, URL: srv.URL, OS: "linux", Arch: "amd64", Client: srv.Client(), Getenv: noEnv, Log: log.New(io.Discard, "", 0)}
			done, _, _, err := installFrom(context.Background(), o, original, asked)
			if b, _ := os.ReadFile(exe); done || string(b) != "old" {
				t.Fatalf("installed %q, the nightly gone back from (err %v)", b, err)
			}
			if !errors.Is(err, errNotAsked) || !strings.Contains(err.Error(), "held back") {
				t.Errorf("err %v", err)
			}
		})
	}
}

// v0.5.4 to v0.5.6 went back to stable with the channel held (prerelease-held) and a record of
// each install that went back (murmur.updateBack). A config they left still reads as the nightly
// channel, and both go once a newer version takes the hold off.
func TestAnOldHoldIsTakenOff(t *testing.T) {
	path := global(t)
	gitDir := repo(t)
	const bad = "1.2.5-nightly.20261101"
	gitConfig(t, "--file", path, "murmur.channel", "prerelease-held")
	gitConfig(t, "--file", path, "murmur.updateSkip", bad)
	gitConfig(t, "--file", path, "murmur.updateBack", bad+" /old/mur")
	list := []rel{{"v1.2.5-nightly.20261102", true}, {"v" + bad, true}, {"v1.2.4", false}}
	if got := installed(t, releases(t, "v1.2.4", list), gitDir, "1.2.4"); got != "1.2.5-nightly.20261102" {
		t.Fatalf("the next nightly: installed %q", got)
	}
	b, _ := os.ReadFile(path)
	if s := string(b); !strings.Contains(s, "channel = prerelease\n") || strings.Contains(s, "updateSkip") || strings.Contains(s, "updateBack") {
		t.Fatalf("global config after the hold:\n%s", b)
	}
}
