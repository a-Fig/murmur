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

// rawSlashUsers are the user names the raw-/ tests try: one, and none.
var rawSlashUsers = map[string]string{"user": "FAKEUSER-raw1", "empty user": ""}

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

// requireGitShowsTheLogin fails the test where this git keeps the login out of its message: these
// URLs are the ones where it doesn't, so a git that does proves nothing here, and a skip would
// let a change in git hide that.
func (b *box) requireGitShowsTheLogin(t *testing.T, r loginRemote) {
	t.Helper()
	if !b.gitShowsTheLogin(t, r) {
		t.Fatalf("git doesn't print %q or %q for %s, so this test shows nothing", r.plain, r.enc, r.url)
	}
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
		if strings.Contains(out, secret) {
			t.Errorf("%s shows the login %q:\n%s", what, secret, out)
		}
	}
}

// `mur init` fails on a remote that turns its login down, and git's message holds the login. What
// init prints keeps the host and drops the login.
func TestInitShowsNoLoginWhenTheRemoteFails(t *testing.T) {
	for name, login := range logins {
		for _, args := range [][]string{{"init"}, {"init", "--refs-only"}} {
			t.Run(name+"/"+strings.Join(args, " "), func(t *testing.T) {
				b := newBox(t)
				b.noPrompts()
				r := newLoginRemote(t, login)
				git(t, b.clone, "remote", "set-url", "origin", r.url)
				if !b.gitShowsTheLogin(t, r) {
					t.Skip("this git keeps the login out of its own message")
				}
				out, code := b.run(b.clone, args...)
				if code == 0 {
					t.Fatalf("mur %s on a remote that refuses: exit 0\n%s", strings.Join(args, " "), out)
				}
				notShown(t, "mur "+strings.Join(args, " "), out, r)
				if !strings.Contains(out, r.host) {
					t.Errorf("the host %s is gone from what mur says:\n%s", r.host, out)
				}
			})
		}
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

// join names the remote in its messages, and a remote named by its URL has the login in it.
func TestJoinShowsNoLoginInARemoteNamedByItsURL(t *testing.T) {
	b := newBox(t)
	b.noPrompts()
	r := newLoginRemote(t, logins["ghp"])
	git(t, b.clone, "config", "murmur.remote", r.url)
	out, code := b.run(b.clone, "join")
	if code == 0 {
		t.Fatalf("join with no such remote: exit 0\n%s", out)
	}
	notShown(t, "mur join", out, r)
	if !strings.Contains(out, "has no remote") || !strings.Contains(out, r.host) {
		t.Errorf("join lost the reason or the host:\n%s", out)
	}

	git(t, b.clone, "config", "remote."+r.url+".url", r.url)
	out, code = b.run(b.clone, "join")
	if code == 0 {
		t.Fatalf("join with a remote that refuses: exit 0\n%s", out)
	}
	notShown(t, "mur join", out, r)
	if !strings.Contains(out, "needs a sign-in") || !strings.Contains(out, r.host) {
		t.Errorf("join lost the reason or the host:\n%s", out)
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

// What init says about the remote, when the remote is named by a URL with a login in it, names it
// without the login. The name here is a made-up URL that git takes as a remote's name, configured to
// the clone's real remote. Only --refs-only gets through with such a name: init's fetch of the
// branch goes to the name as an address.
func TestInitNamesARemoteWithoutItsLogin(t *testing.T) {
	b := newBox(t)
	b.noPrompts()
	const name = "http://FAKETOKEN-name-1@git.example.invalid/o/r.git"
	git(t, b.clone, "config", "remote."+name+".url", b.remote)
	git(t, b.clone, "config", "murmur.remote", name)
	out := b.mustRun(b.clone, "init", "--refs-only")
	if strings.Contains(out, "FAKETOKEN-name-1") || !strings.Contains(out, "on http://git.example.invalid/o/r.git") {
		t.Errorf("init names the remote as:\n%s", out)
	}
}

// A push goes to a remote's pushurl when it has one, so init can fail there while the fetch side
// answers: the login is in the pushurl, and git's message about the push holds it.
func TestInitShowsNoLoginWhenThePushURLFails(t *testing.T) {
	b := newBox(t)
	b.noPrompts()
	r := newLoginRemote(t, logins["plain"])
	git(t, b.clone, "config", "remote.origin.pushurl", r.url)
	if !b.gitShowsTheLogin(t, r) {
		t.Skip("this git keeps the login out of its own message")
	}
	out, code := b.run(b.clone, "init")
	if code == 0 {
		t.Fatalf("mur init with a pushurl that refuses: exit 0\n%s", out)
	}
	notShown(t, "mur init", out, r)
	if !strings.Contains(out, r.host) {
		t.Errorf("the host %s is gone from what mur says:\n%s", r.host, out)
	}
}

// A password with a raw / in it, in the URL of the clone's remote: git prints the whole address
// as typed, whichever of init's two forms runs. The test fails, not skips, where git hides it.
func TestInitShowsNoRawSlashPasswordWhenTheRemoteFails(t *testing.T) {
	for name, user := range rawSlashUsers {
		for _, args := range [][]string{{"init"}, {"init", "--refs-only"}} {
			t.Run(name+"/"+strings.Join(args, " "), func(t *testing.T) {
				b := newBox(t)
				b.noPrompts()
				r := newRawSlashRemote(user)
				git(t, b.clone, "remote", "set-url", "origin", r.url)
				b.requireGitShowsTheLogin(t, r)
				out, code := b.run(b.clone, args...)
				if code == 0 {
					t.Fatalf("mur %s on a remote that can't be reached: exit 0\n%s", strings.Join(args, " "), out)
				}
				notShown(t, "mur "+strings.Join(args, " "), out, r)
				if !strings.Contains(out, r.host) {
					t.Errorf("the host %s is gone from what mur says:\n%s", r.host, out)
				}
			})
		}
	}
}

// join names the remote it was given, and one named by a URL with a raw / in its password
// holds the password.
func TestJoinShowsNoRawSlashPasswordInARemoteNamedByItsURL(t *testing.T) {
	for name, user := range rawSlashUsers {
		t.Run(name, func(t *testing.T) {
			b := newBox(t)
			b.noPrompts()
			r := newRawSlashRemote(user)
			git(t, b.clone, "config", "murmur.remote", r.url)
			out, code := b.run(b.clone, "join")
			if code == 0 {
				t.Fatalf("join with no such remote: exit 0\n%s", out)
			}
			notShown(t, "mur join", out, r)
			if !strings.Contains(out, "has no remote") || !strings.Contains(out, r.host) {
				t.Errorf("join lost the reason or the host:\n%s", out)
			}

			// With a remote of that name, git is asked about it and says the address as typed.
			git(t, b.clone, "config", "remote."+r.url+".url", r.url)
			b.requireGitShowsTheLogin(t, r)
			out, code = b.run(b.clone, "join")
			if code == 0 {
				t.Fatalf("join with a remote that can't be reached: exit 0\n%s", out)
			}
			notShown(t, "mur join", out, r)
		})
	}
}

// A newline in a username, as %0a: git warns, and the warning has the address as typed.
func TestInitShowsNoLoginWithANewlineInIt(t *testing.T) {
	for _, args := range [][]string{{"init"}, {"init", "--refs-only"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			b := newBox(t)
			b.noPrompts()
			r := newNewlineRemote(t)
			git(t, b.clone, "remote", "set-url", "origin", r.url)
			b.requireGitShowsTheLogin(t, r)
			out, code := b.run(b.clone, args...)
			if code == 0 {
				t.Fatalf("mur %s on a remote that can't be used: exit 0\n%s", strings.Join(args, " "), out)
			}
			notShown(t, "mur "+strings.Join(args, " "), out, r)
			if !strings.Contains(out, r.host) {
				t.Errorf("the host %s is gone from what mur says:\n%s", r.host, out)
			}
		})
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
