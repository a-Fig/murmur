package join

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A remote named by its URL, as `git config murmur.remote <url>` can, puts that name in join's
// messages. A login in the URL stays out of them.
func TestSetUpHidesALoginInARemoteNamedByItsURL(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("WWW-Authenticate", `Basic realm="test"`)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	t.Setenv("GIT_ASKPASS", "")
	t.Setenv("SSH_ASKPASS", "")
	host := strings.TrimPrefix(srv.URL, "http://")
	const token = "FAKETOKEN-join-1"
	url := "http://" + token + "@" + host + "/x.git"

	t.Run("no remote of that name", func(t *testing.T) {
		p, _ := clone(t)
		git(t, p.GitDir, "config", "murmur.remote", url)
		err := setUp(context.Background(), p.GitDir)
		if err == nil || !strings.Contains(err.Error(), "has no remote") {
			t.Fatalf("setUp error = %v, want the missing remote", err)
		}
		if strings.Contains(err.Error(), token) || !strings.Contains(err.Error(), host) {
			t.Errorf("the error is %q", err)
		}
	})
	t.Run("a remote that is its own URL", func(t *testing.T) {
		p, _ := clone(t)
		git(t, p.GitDir, "config", "credential.helper", "")
		git(t, p.GitDir, "config", "core.askPass", "")
		git(t, p.GitDir, "config", "remote."+url+".url", url)
		git(t, p.GitDir, "config", "murmur.remote", url)
		err := setUp(context.Background(), p.GitDir)
		if err == nil || !strings.Contains(err.Error(), "needs a sign-in") {
			t.Fatalf("setUp error = %v, want a sign-in", err)
		}
		if strings.Contains(err.Error(), token) || !strings.Contains(err.Error(), host) {
			t.Errorf("the error is %q", err)
		}
	})
}
