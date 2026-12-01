package main

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A remote whose URL has a login in it, and a server that turns the login down, so that git
// fails and says what it was given. These tests show what mur then prints.
type loginRemote struct {
	url   string   // with the login
	host  string   // what stays of it: host and port
	plain string   // the login as it was typed in the URL
	enc   string   // the same, as it is in the URL
	extra []string // more of it that must not show
}

// turnsDownLogins is a server on 127.0.0.1 that answers every request with a demand for a sign-in.
func turnsDownLogins(t *testing.T) (host string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("WWW-Authenticate", `Basic realm="test"`)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	t.Cleanup(srv.Close)
	return strings.TrimPrefix(srv.URL, "http://")
}

func newLoginRemote(t *testing.T, login string) loginRemote {
	t.Helper()
	host := turnsDownLogins(t)
	enc := url.PathEscape(login)
	enc = strings.ReplaceAll(enc, "@", "%40")
	enc = strings.ReplaceAll(enc, "/", "%2F")
	return loginRemote{url: "http://" + enc + "@" + host + "/x.git", host: host, plain: login, enc: enc}
}

// newRawSlashRemote is a URL whose password has a raw / in it, which no URL parser accepts: git
// reads what comes before the / as a host and a port, fails on the port without connecting, and
// prints the whole address. A made-up host stands in for the remote, as nothing is asked of it.
func newRawSlashRemote(user string) loginRemote {
	r := loginRemote{
		url:   "http://" + user + ":FAKEPASS-raw2/FAKEPASS-raw3@git.example.invalid/x.git",
		host:  "git.example.invalid",
		plain: "FAKEPASS-raw2",
		enc:   "FAKEPASS-raw3",
	}
	if user != "" {
		r.extra = []string{user}
	}
	return r
}

// newNewlineRemote is a URL whose username has a %0a (a newline) in it: git warns about it and
// prints the address as typed.
func newNewlineRemote(t *testing.T) loginRemote {
	t.Helper()
	host := turnsDownLogins(t)
	return loginRemote{url: "http://FAKEAAA%0aFAKEBBB@" + host + "/x.git", host: host, plain: "FAKEAAA", enc: "FAKEBBB"}
}

// logins are made-up: a token as a username, one shaped like a GitHub one, and one with characters
// a URL has to encode.
var logins = map[string]string{
	"plain":   "FAKETOKEN-errtext-1234",
	"ghp":     "ghp_FAKEFAKEFAKEFAKEFAKEFAKEFAKEFAKE0123",
	"encoded": "FAKETOKEN-errtext/pct@5678",
}

// noPrompts keeps a box's git from asking anyone or consulting a credential helper, from going
// through a proxy the machine has set, and from translating its messages.
func (b *box) noPrompts() {
	b.extraEnv = append(b.extraEnv, "CLAUDECODE=1", "GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=", "SSH_ASKPASS=",
		"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=credential.helper", "GIT_CONFIG_VALUE_0=",
		"HTTP_PROXY=", "HTTPS_PROXY=", "ALL_PROXY=", "http_proxy=", "https_proxy=", "all_proxy=",
		"NO_PROXY=127.0.0.1", "no_proxy=127.0.0.1", "LC_ALL=C", "LANGUAGE=C")
}

// gitShowsTheLogin says whether this machine's git, failing on the remote, prints its login. Wording
// and masking differ between git versions; where git keeps it out of its own message, mur has
// nothing to hide, and the test says so instead of passing for nothing.
func (b *box) gitShowsTheLogin(t *testing.T, r loginRemote) bool {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "ls-remote", r.url)
	cmd.Dir = b.clone
	cmd.Env = append(b.env(), b.extraEnv...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	cmd.Run()
	return strings.Contains(out.String(), r.plain) || strings.Contains(out.String(), r.enc)
}

func notShown(t *testing.T, what, out string, r loginRemote) {
	t.Helper()
	for _, secret := range append([]string{r.plain, r.enc}, r.extra...) {
		if secret != "" && strings.Contains(out, secret) {
			t.Errorf("%s shows the login %q:\n%s", what, secret, out)
		}
	}
}

// What mur prints, when a remote's URL has a login in it, keeps the host and drops the login: one
// case for each shape of URL and each command path that prints it. Where git itself keeps the
// login out of its message there is nothing to hide: a remote on 127.0.0.1 then skips, and the
// shapes git always prints as typed (a raw / in a password, a newline in a username) fail, since a
// skip would let a change in git hide that.
func TestWhatMurPrintsHoldsNoLogin(t *testing.T) {
	const (
		anyGit = iota
		skipIfGitHides
		failIfGitHides
	)
	origin := func(t *testing.T, b *box, r loginRemote) { git(t, b.clone, "remote", "set-url", "origin", r.url) }
	// A push goes to a remote's pushurl when it has one, so init fails there while the fetch side
	// answers, and git's message about the push holds the login.
	pushURL := func(t *testing.T, b *box, r loginRemote) { git(t, b.clone, "config", "remote.origin.pushurl", r.url) }
	// The bus's remote named by a URL: join names it in its messages.
	named := func(t *testing.T, b *box, r loginRemote) { git(t, b.clone, "config", "murmur.remote", r.url) }
	// And a remote of that name, so git is asked about it and says the address as typed.
	namedRemote := func(t *testing.T, b *box, r loginRemote) {
		named(t, b, r)
		git(t, b.clone, "config", "remote."+r.url+".url", r.url)
	}
	login := func(name string) func(*testing.T) loginRemote {
		return func(t *testing.T) loginRemote { return newLoginRemote(t, logins[name]) }
	}
	rawSlash := func(user string) func(*testing.T) loginRemote {
		return func(*testing.T) loginRemote { return newRawSlashRemote(user) }
	}
	for _, c := range []struct {
		name   string
		remote func(*testing.T) loginRemote
		setup  func(*testing.T, *box, loginRemote)
		args   []string
		git    int      // what to do where git keeps the login out of its own message
		ok     bool     // the command succeeds
		host   bool     // what mur prints names the host
		want   []string // and says this
	}{
		{"init/login", login("plain"), origin, []string{"init"}, skipIfGitHides, false, true, nil},
		{"init --refs-only/encoded login", login("encoded"), origin, []string{"init", "--refs-only"}, skipIfGitHides, false, true, nil},
		{"init/push URL", login("plain"), pushURL, []string{"init"}, skipIfGitHides, false, true, nil},
		{"init/raw slash", rawSlash("FAKEUSER-raw1"), origin, []string{"init"}, failIfGitHides, false, true, nil},
		{"init --refs-only/raw slash, no user", rawSlash(""), origin, []string{"init", "--refs-only"}, failIfGitHides, false, true, nil},
		{"init/newline", newNewlineRemote, origin, []string{"init"}, failIfGitHides, false, true, nil},
		{"join/no such remote", login("ghp"), named, []string{"join"}, anyGit, false, true, []string{"has no remote"}},
		{"join/remote that refuses", login("ghp"), namedRemote, []string{"join"}, anyGit, false, true, []string{"needs a sign-in"}},
		{"join/raw slash, no such remote", rawSlash("FAKEUSER-raw1"), named, []string{"join"}, anyGit, false, true, []string{"has no remote"}},
		{"join/raw slash remote, no user", rawSlash(""), namedRemote, []string{"join"}, failIfGitHides, false, false, nil},
		// init names the remote it set up on. The name here is a made-up URL that git takes as a
		// remote's name, configured to the clone's real remote. Only --refs-only gets through with
		// such a name: init's fetch of the branch goes to the name as an address.
		{"init --refs-only/names the remote", func(*testing.T) loginRemote {
			return loginRemote{url: "http://FAKETOKEN-name-1@git.example.invalid/o/r.git", host: "git.example.invalid", plain: "FAKETOKEN-name-1"}
		}, func(t *testing.T, b *box, r loginRemote) {
			git(t, b.clone, "config", "remote."+r.url+".url", b.remote)
			named(t, b, r)
		}, []string{"init", "--refs-only"}, anyGit, true, false, []string{"on http://git.example.invalid/o/r.git"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := newBox(t)
			b.noPrompts()
			r := c.remote(t)
			c.setup(t, b, r)
			if c.git != anyGit && !b.gitShowsTheLogin(t, r) {
				if c.git == skipIfGitHides {
					t.Skip("this git keeps the login out of its own message")
				}
				t.Fatalf("git doesn't print %q or %q for %s, so this test shows nothing", r.plain, r.enc, r.url)
			}
			what := "mur " + strings.Join(c.args, " ")
			out, code := b.run(b.clone, c.args...)
			if (code == 0) != c.ok {
				t.Fatalf("%s: exit %d\n%s", what, code, out)
			}
			notShown(t, what, out, r)
			if c.host && !strings.Contains(out, r.host) {
				t.Errorf("the host %s is gone from what %s says:\n%s", r.host, what, out)
			}
			for _, w := range c.want {
				if !strings.Contains(out, w) {
					t.Errorf("%s doesn't say %q:\n%s", what, w, out)
				}
			}
		})
	}
}

// A daemon that can't start prints why on its stderr, which for a daemon is its log. With the bus's
// remote named by a URL that has a login in it, the log holds no login.
func TestTheDaemonsStartupErrorInTheLogHoldsNoLogin(t *testing.T) {
	b := newBox(t)
	b.noPrompts()
	b.mustRun(b.clone, "init")
	b.mustRun(b.clone, "join") // consent, so that the daemon goes as far as finding its remote
	b.mustRun(b.clone, "stop")
	r := newLoginRemote(t, logins["plain"])
	git(t, b.clone, "config", "murmur.remote", r.url)
	logPath := filepath.Join(b.root, "daemon.log")
	out, code := b.run(b.clone, "daemon", "-C", b.clone, "--log", logPath)
	if code == 0 {
		t.Fatalf("the daemon started with no remote:\n%s", out)
	}
	got := readFile(t, logPath) + out
	notShown(t, "the daemon's log", got, r)
	if !strings.Contains(got, "has no remote") || !strings.Contains(got, r.host) {
		t.Errorf("the log lost the reason or the host:\n%s", got)
	}
}

// The error main prints is cleaned for the terminal and has any login in a URL taken out, whichever
// package it came from.
func TestTheErrorMainPrintsHoldsNoLogin(t *testing.T) {
	err := errors.New("couldn't reach https://FAKETOKEN-main-1@git.example.invalid/o/r.git and http://FAKETOKEN\x1b]0;a/b\x07-main-2@git.example.invalid/x?access_token=FAKEQUERY-main-3 \x1b[2Kdone")
	got := errorText(err)
	for _, secret := range []string{"FAKETOKEN", "FAKEQUERY", "\x1b", "\x07"} {
		if strings.Contains(got, secret) {
			t.Errorf("the error shows %q: %q", secret, got)
		}
	}
	if want := "couldn't reach https://git.example.invalid/o/r.git and http://git.example.invalid/x?REDACTED done"; got != want {
		t.Errorf("the error is %q, want %q", got, want)
	}
}

// The remote chooses the reason it refuses main for, and init prints it. A reason that names an
// address with a login in it, in each form, is printed without the login or the query.
func TestInitShowsNoLoginInARemotesReasonForRefusingMain(t *testing.T) {
	b := newBox(t)
	b.noPrompts()
	report := `#!/bin/sh
size() {
	size=$(dd bs=1 count=4 2>/dev/null)
	[ -n "$size" ] && [ "$size" != 0000 ]
}
data() { line=$(dd bs=1 count=$((0x$size - 4)) 2>/dev/null); }
skip() { dd bs=1 count=$((0x$size - 4)) >/dev/null 2>&1; }
say() { printf '%04x%s' $((${#1} + 4)) "$1"; }
while size; do skip; done
say "version=1"
printf 0000
refs=
while size; do
	data
	set -- $line
	refs="$refs $3"
done
for r in $refs; do say "ng $r see http://FAKEUSER-ref1:FAKEPASS-ref2@git.example.invalid/o/r.git?access_token=FAKEQUERY-ref3 and http://FAKEUSER-ref4:FAKEPASS-ref5/FAKEPASS-ref6@git.example.invalid/o/r.git"; done
printf 0000
`
	if err := os.WriteFile(filepath.Join(b.remote, "hooks", "proc-receive"), []byte(report), 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, b.remote, "config", "receive.procReceiveRefs", "refs/heads/main")
	out, code := b.run(b.clone, "init")
	if code != 0 {
		t.Fatalf("mur init on a remote that refuses main: exit %d\n%s", code, out)
	}
	if !strings.Contains(out, "refused the push to") || !strings.Contains(out, "git.example.invalid/o/r.git") {
		t.Fatalf("init didn't print the refusal, or lost the address in it:\n%s", out)
	}
	secrets := []string{"FAKEUSER-ref1", "FAKEPASS-ref2", "FAKEQUERY-ref3", "FAKEUSER-ref4", "FAKEPASS-ref5", "FAKEPASS-ref6"}
	for _, secret := range secrets {
		if strings.Contains(out, secret) {
			t.Errorf("the refusal shows %q:\n%s", secret, out)
		}
	}

	// A second init finds the fallback branch already holding the section, and prints the refusal
	// again by another path.
	out, code = b.run(b.clone, "init")
	if code != 0 {
		t.Fatalf("the second mur init: exit %d\n%s", code, out)
	}
	if !strings.Contains(out, "refused the push to") || !strings.Contains(out, "already has the section") ||
		!strings.Contains(out, "git.example.invalid/o/r.git") {
		t.Fatalf("the second init didn't print the refusal and that the branch has the section:\n%s", out)
	}
	for _, secret := range secrets {
		if strings.Contains(out, secret) {
			t.Errorf("the second refusal shows %q:\n%s", secret, out)
		}
	}
}
