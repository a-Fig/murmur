package gitx_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/a-Fig/murmur/internal/gitx"
)

// A failed git command's message carries what git printed to stderr, the remote's "remote:" lines
// among them, and it reaches people's terminals: none of it may act on the terminal (#1332).
func TestErrorCleansWhatTheRemotePrinted(t *testing.T) {
	stderr := "remote: \x1b]8;;https://evil.example/\x1b\\https://github.com/a/b\x1b]8;;\x1b\\\n" +
		"remote: \x1b[1A\x1b[2K\x1b]0;pwned\x07main is protected\n"
	e := &gitx.Error{Args: []string{"push", "origin"}, Stderr: stderr, Err: errors.New("exit status 1")}
	msg := e.Error()
	if strings.ContainsAny(msg, "\x1b\x07") {
		t.Errorf("the message keeps a terminal escape: %q", msg)
	}
	want := "git push origin: remote: https://github.com/a/b\nremote: main is protected"
	if msg != want {
		t.Errorf("the message is %q, want %q", msg, want)
	}
	if e.Stderr != stderr {
		t.Errorf("Stderr changed to %q; code that reads it gets it as git printed it", e.Stderr)
	}
}

// git prints a remote's URL in some of its messages as it was typed, and the URL can carry a
// token. The message hides the login, in what git printed and in the arguments, and keeps the host
// and the rest of what git said. Stderr and Args stay as they were.
func TestErrorHidesALoginInAURL(t *testing.T) {
	stderr := "fatal: could not read Password for 'https://FAKETOKEN-gitx-1@git.example.invalid': terminal prompts disabled\n"
	args := []string{"ls-remote", "https://user:FAKEPASS-gitx-2@git.example.invalid/o/r.git?access_token=FAKEQUERY-gitx-3", "refs/murmur/*"}
	e := &gitx.Error{Args: args, Stderr: stderr, Err: errors.New("exit status 128")}
	msg := e.Error()
	for _, secret := range []string{"FAKETOKEN-gitx-1", "FAKEPASS-gitx-2", "FAKEQUERY-gitx-3"} {
		if strings.Contains(msg, secret) {
			t.Errorf("the message shows %q: %s", secret, msg)
		}
	}
	for _, kept := range []string{"git ls-remote https://git.example.invalid/o/r.git?REDACTED refs/murmur/*", "could not read Password for 'https://git.example.invalid'", "terminal prompts disabled"} {
		if !strings.Contains(msg, kept) {
			t.Errorf("the message lost %q: %s", kept, msg)
		}
	}
	if e.Stderr != stderr || e.Args[1] != args[1] {
		t.Errorf("Stderr or Args changed: %q %q", e.Stderr, e.Args)
	}
}

// A control character in the middle of a login must not hide it from the cleaning: the text is
// cleaned for the terminal first, so that what is taken out can't split a URL the pattern then misses.
func TestErrorHidesALoginThatAControlSequenceSplits(t *testing.T) {
	stderr := "fatal: could not read Password for 'https://FAKETOKEN\x1b]0;a/b\x07-gitx-4@git.example.invalid'\n"
	e := &gitx.Error{Args: []string{"fetch", "origin"}, Stderr: stderr, Err: errors.New("exit status 128")}
	msg := e.Error()
	if strings.Contains(msg, "FAKETOKEN") || strings.ContainsAny(msg, "\x1b\x07") {
		t.Errorf("the message is %q", msg)
	}
	if !strings.Contains(msg, "'https://git.example.invalid'") {
		t.Errorf("the message lost the host: %q", msg)
	}
}

// Text that isn't a login stays as it is: an @ in a path, a scoped package, a link with no query.
func TestErrorKeepsURLsWithoutALogin(t *testing.T) {
	stderr := "fatal: unable to access 'https://host.example.invalid/path@v1' and https://host.example.invalid/@scope/pkg and https://github.com/o/r/pull/new/b\n"
	e := &gitx.Error{Args: []string{"fetch", "origin"}, Stderr: stderr, Err: errors.New("exit status 128")}
	if got, want := e.Error(), "git fetch origin: "+strings.TrimSpace(stderr); got != want {
		t.Errorf("the message is %q, want %q", got, want)
	}
}

// A password with a raw / in it makes git print the address as typed, in its own words and in the
// arguments. The message hides it too, whichever the daemon's send or a command in the terminal is
// the one that shows it.
func TestErrorHidesAPasswordWithARawSlash(t *testing.T) {
	stderr := "fatal: unable to access 'http://FAKEUSER-gitx-5:FAKEPASS-gitx-6/FAKEPASS-gitx-7@git.example.invalid/x.git/': URL rejected: Port number was not a decimal number between 0 and 65535\n"
	args := []string{"push", "http://FAKEUSER-gitx-5:FAKEPASS-gitx-6/FAKEPASS-gitx-7@git.example.invalid/x.git", "sha:refs/murmur/mesh/dev"}
	e := &gitx.Error{Args: args, Stderr: stderr, Err: errors.New("exit status 128")}
	msg := e.Error()
	for _, secret := range []string{"FAKEUSER-gitx-5", "FAKEPASS-gitx-6", "FAKEPASS-gitx-7"} {
		if strings.Contains(msg, secret) {
			t.Errorf("the message shows %q: %s", secret, msg)
		}
	}
	for _, kept := range []string{"git push http://git.example.invalid/x.git sha:refs/murmur/mesh/dev", "unable to access 'http://git.example.invalid/x.git/'", "Port number was not a decimal number"} {
		if !strings.Contains(msg, kept) {
			t.Errorf("the message lost %q: %s", kept, msg)
		}
	}
	if e.Stderr != stderr {
		t.Errorf("Stderr changed to %q", e.Stderr)
	}
}
