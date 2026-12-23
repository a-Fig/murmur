package bus

import (
	"context"
	"maps"
	"net"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/a-Fig/murmur/internal/brand"
	"github.com/a-Fig/murmur/internal/gitx"
)

// listed is a clone whose remote is served over HTTPS by git's own http-backend, or by answer
// where that is set, and counts what reached the server.
type listed struct {
	clone, remote string
	repo          *Repo
	answer        func(http.ResponseWriter, *http.Request)
	requests      atomic.Int32
	connections   atomic.Int32
	said          atomic.Int32 // the times it logged that git takes over
}

func lgit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.invalid"}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func newListed(t *testing.T) *listed {
	// Whoever runs the tests may have a proxy or certificates of their own, which leave it to git.
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	for _, name := range []string{"HTTPS_PROXY", "https_proxy", "ALL_PROXY", "all_proxy", "SSL_CERT_FILE", "SSL_CERT_DIR", "SSLKEYLOGFILE"} {
		t.Setenv(name, "")
	}
	root := t.TempDir()
	f := &listed{clone: filepath.Join(root, "clone"), remote: filepath.Join(root, "remote.git")}
	lgit(t, root, "init", "-q", "--bare", f.remote)
	lgit(t, root, "init", "-q", f.clone)
	backend := filepath.Join(lgit(t, root, "--exec-path"), "git-http-backend")
	if runtime.GOOS == "windows" {
		backend += ".exe"
	}
	if _, err := os.Stat(backend); err != nil {
		t.Skip("this git comes without git-http-backend")
	}
	serve := &cgi.Handler{Path: backend, Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1", "GIT_PROTOCOL=version=2"},
		InheritEnv: []string{"PATH", "SystemRoot", "GIT_CONFIG_NOSYSTEM", "GIT_CONFIG_GLOBAL"}}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.requests.Add(1)
		if f.answer != nil {
			f.answer(w, r)
			return
		}
		serve.ServeHTTP(w, r)
	}))
	srv.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			f.connections.Add(1)
		}
	}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	lgit(t, f.clone, "remote", "add", "origin", srv.URL+"/remote.git")
	f.repo = &Repo{Git: gitx.Git{Dir: filepath.Join(f.clone, ".git")}, Remote: "origin"}
	f.repo.KeepConnection(func(format string, args ...any) { f.said.Add(1); t.Logf(format, args...) })
	t.Cleanup(f.repo.Close)
	f.repo.lister.limit = time.Minute // git's http-backend can be slow to start on a busy machine
	f.repo.lister.client.Transport.(*http.Transport).TLSClientConfig = srv.Client().Transport.(*http.Transport).TLSClientConfig
	return f
}

// The server's own answer, read here, is what git ls-remote lists.
func TestListingIsGits(t *testing.T) {
	f := newListed(t)
	ctx := context.Background()
	check := func(what string, want int) {
		t.Helper()
		got, ok := f.repo.lister.list(ctx)
		if !ok {
			t.Fatalf("%s: the server wasn't asked, or its answer wasn't taken", what)
		}
		byGit, err := (&Repo{Git: f.repo.Git, Remote: f.remote}).ListRemote(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != want || !maps.Equal(got, byGit) {
			t.Errorf("%s: listed %v, git %v, want %d refs", what, got, byGit, want)
		}
	}
	check("an empty remote", 0)
	tree := lgit(t, f.remote, "hash-object", "-w", "-t", "tree", os.DevNull)
	for i, ref := range []string{"refs/heads/main", "refs/tags/v1", "refs/murmurs/no", brand.MeshPrefix + "x-0001", brand.NamesRef, fetchPrefix + "1/x"} {
		lgit(t, f.remote, "update-ref", ref, lgit(t, f.remote, "commit-tree", "-m", string(rune('a'+i)), tree))
	}
	check("two bus refs among others", 2)
	lgit(t, f.remote, "update-ref", "-d", brand.NamesRef)
	check("one deleted", 1)
	if n := f.connections.Load(); n != 1 {
		t.Errorf("three listings took %d connections, want 1", n)
	}
	if n := f.requests.Load(); n != 3 {
		t.Errorf("three listings took %d requests, want 3", n)
	}
}

// Anything but a whole listing is left to git, and the server is then let be for a while. A
// listing cut short above all: a presence missing from it would read as a device that left.
func TestAnswersThatAreNoListing(t *testing.T) {
	sha := strings.Repeat("a", 40)
	line := pktLine(sha + " " + brand.MeshPrefix + "x-0001\n")
	const result = "application/x-git-upload-pack-result"
	for _, c := range []struct {
		name, kind, body string
		status           int
		ok               bool
		pause            time.Duration
	}{
		{"a listing", result, line + "0000", 200, true, 0},
		{"nothing listed", result, "0000", 200, true, 0},
		{"cut short between lines", result, line, 200, false, afterFailure},
		{"cut short in a line", result, line + line[:20], 200, false, afterFailure},
		{"empty", result, "", 200, false, afterFailure},
		{"more after its end", result, line + "0000" + line, 200, false, afterFailure},
		{"an error from the server", result, pktLine("ERR no such thing\n"), 200, false, afterFailure},
		{"a SHA-256 repository", result, pktLine(strings.Repeat("a", 64)+" "+brand.NamesRef+"\n") + "0000", 200, false, afterFailure},
		{"a page to sign in to a network", "text/html", "<html>", 200, false, afterFailure},
		{"a redirect", "text/html", "", 301, false, afterFailure},
		{"too many requests", "text/plain", "", 429, false, afterFailure},
		{"a private repository", "text/plain", "Repository not found.", 401, false, afterRefusal},
		{"forbidden", "text/plain", "", 403, false, afterRefusal},
		{"no such repository", "text/plain", "", 404, false, afterRefusal},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newListed(t)
			f.answer = func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "" {
					t.Error("a login was sent")
				}
				w.Header().Set("Content-Type", c.kind)
				w.Header().Set("Location", "/elsewhere.git/git-upload-pack")
				w.WriteHeader(c.status)
				w.Write([]byte(c.body))
			}
			began := time.Now()
			if refs, ok := f.repo.lister.list(context.Background()); ok != c.ok {
				t.Fatalf("listed %v, %t; want %t", refs, ok, c.ok)
			}
			if c.ok {
				return
			}
			if paused := f.repo.lister.pauseTo.Sub(began); paused < c.pause || paused > c.pause+time.Minute {
				t.Errorf("git lists for %s, want %s", paused, c.pause)
			}
			if n := f.said.Load(); n != 1 {
				t.Errorf("logged %d times that git takes over, want once", n)
			}
			f.repo.lister.list(context.Background())
			if n := f.requests.Load(); n != 1 {
				t.Errorf("the server was asked %d times, want once", n)
			}
			f.repo.lister.pauseTo = time.Now()
			f.repo.lister.list(context.Background())
			if n := f.requests.Load(); n != 2 {
				t.Errorf("after the pause the server had been asked %d times, want twice", n)
			}
		})
	}
}

// Where git would reach the remote another way, through a proxy or with a login or certificates of
// the person's, git does it.
func TestSettingsLeftToGit(t *testing.T) {
	f := newListed(t)
	ctx := context.Background()
	own := lgit(t, f.clone, "remote", "get-url", "origin")
	host := strings.TrimPrefix(strings.TrimSuffix(own, "/remote.git"), "https://")
	if got := f.repo.lister.settings(ctx); got != own+"/git-upload-pack" {
		t.Fatalf("with no settings the server is asked at %q", got)
	}
	for _, c := range []struct {
		key, value string
		same       bool
	}{
		{"http.sslBackend", "openssl", true},
		{"http.postBuffer", "1000000", true},
		{"remote.origin.pushurl", "git@example.invalid:x.git", true},
		{"remote.other.proxy", "http://127.0.0.1:1", true},
		{"http.proxy", "http://127.0.0.1:1", false},
		{"http.extraHeader", "Authorization: x", false},
		{"http.https://" + host + ".extraHeader", "Authorization: x", false},
		{"http.sslCAInfo", "/somewhere/ca.pem", false},
		{"http.sslVerify", "false", false},
		{"http.cookieFile", "/somewhere/cookies", false},
		{"remote.origin.proxy", "http://127.0.0.1:1", false},
		{"protocol.version", "0", false},
		{"remote.origin.url", "https://user:pass@" + host + "/remote.git", false},
		{"remote.origin.url", "http://" + host + "/remote.git", false},
		{"remote.origin.url", "git@example.invalid:x/y.git", false},
		{"remote.origin.url", "ssh://git@example.invalid/x/y.git", false},
		{"remote.origin.url", f.remote, false},
		{"url.git@example.invalid:.insteadOf", "https://" + host + "/", false},
	} {
		lgit(t, f.clone, "config", c.key, c.value)
		if got := f.repo.lister.settings(ctx) != ""; got != c.same {
			t.Errorf("with %s = %s the server is asked here: %t, want %t", c.key, c.value, got, c.same)
		}
		if c.key == "remote.origin.url" {
			lgit(t, f.clone, "config", c.key, own)
		} else {
			lgit(t, f.clone, "config", "--unset", c.key)
		}
	}
	for _, name := range []string{"https_proxy", "ALL_PROXY", "GIT_SSL_NO_VERIFY", "GIT_PROXY_SSL_CAINFO"} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(name, "1")
			if got := f.repo.lister.settings(ctx); got != "" {
				t.Errorf("with %s set the server is asked at %q", name, got)
			}
		})
	}
	t.Run("a system's certificates", func(t *testing.T) {
		system := filepath.Join(t.TempDir(), "system")
		lgit(t, f.clone, "config", "--file", system, "http.sslCAInfo", "/etc/ssl/certs/ca-bundle.crt")
		t.Setenv("GIT_CONFIG_NOSYSTEM", "")
		t.Setenv("GIT_CONFIG_SYSTEM", system)
		if got := f.repo.lister.settings(ctx); got == "" {
			t.Error("the certificates git was installed with left it to git")
		}
	})
}

// A remote set to another address is the one listed next, and git takes over where it has to.
func TestListingFollowsTheRemote(t *testing.T) {
	f := newListed(t)
	ctx := context.Background()
	if _, err := f.repo.ListRemote(ctx); err != nil || f.requests.Load() != 1 {
		t.Fatalf("ListRemote: %v, after %d requests", err, f.requests.Load())
	}
	other := filepath.Join(t.TempDir(), "other.git")
	lgit(t, f.clone, "init", "-q", "--bare", other)
	tree := lgit(t, other, "hash-object", "-w", "-t", "tree", os.DevNull)
	lgit(t, other, "update-ref", brand.NamesRef, lgit(t, other, "commit-tree", "-m", "a", tree))
	lgit(t, f.clone, "remote", "set-url", "origin", other)
	refs, err := f.repo.ListRemote(ctx)
	if err != nil || len(refs) != 1 || refs[brand.NamesRef] == "" {
		t.Errorf("after the remote moved ListRemote = %v, %v; want the new one's ref", refs, err)
	}
	if n := f.requests.Load(); n != 1 {
		t.Errorf("the old remote was asked %d times, want once", n)
	}
}

// A server closes a connection that has been idle, maybe just as the next listing is sent on it.
// That listing is sent again, on a new one, and isn't taken for a server that fails.
func TestListingOnAConnectionJustClosed(t *testing.T) {
	f := newListed(t)
	var closed, keyed atomic.Bool
	f.answer = func(w http.ResponseWriter, r *http.Request) {
		if _, sent := r.Header["Idempotency-Key"]; sent {
			keyed.Store(true)
		}
		if f.requests.Load() == 2 {
			conn, _, err := http.NewResponseController(w).Hijack()
			if err == nil {
				closed.Store(true)
				_ = conn.Close()
			}
			return
		}
		w.Header().Set("Content-Type", "application/x-git-upload-pack-result")
		_, _ = w.Write([]byte("0000"))
	}
	for i := range 2 {
		if _, ok := f.repo.lister.list(context.Background()); !ok {
			t.Fatalf("listing %d was left to git", i+1)
		}
	}
	if n := f.requests.Load(); n != 3 || !closed.Load() {
		t.Errorf("%d requests, want 3: one, one on the connection as it closed, and that one again", n)
	}
	if keyed.Load() {
		t.Error("the server was sent an Idempotency-Key header, which git doesn't send")
	}
}

// A server that stops answering, before its answer or partway through, is given up on in time for git
// to list, whatever of the listing it had sent.
func TestListingFromAServerThatStalls(t *testing.T) {
	for _, sends := range []string{"", pktLine(strings.Repeat("a", 40) + " " + brand.MeshPrefix + "x-0001\n")} {
		f := newListed(t)
		f.repo.lister.limit = listingLimit
		over := make(chan struct{})
		t.Cleanup(func() { close(over) }) // before the server's own Close, which waits for the answer
		f.answer = func(w http.ResponseWriter, r *http.Request) {
			if sends != "" {
				w.Header().Set("Content-Type", "application/x-git-upload-pack-result")
				_, _ = w.Write([]byte(sends))
				_ = http.NewResponseController(w).Flush()
			}
			<-over
		}
		began := time.Now()
		if refs, ok := f.repo.lister.list(context.Background()); ok {
			t.Errorf("after %q and no more, listed %v", sends, refs)
		}
		if took := time.Since(began); took > listingLimit+3*time.Second {
			t.Errorf("gave up on the server after %s, want %s", took, listingLimit)
		}
		if f.requests.Load() != 1 || f.said.Load() != 1 {
			t.Errorf("%d requests and %d log lines, want one of each", f.requests.Load(), f.said.Load())
		}
	}
}
