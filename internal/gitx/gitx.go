// Package gitx runs the git binary. Running git, rather than linking a git library, gives Murmur
// each user's credential helpers, SSH config and URL rewrites with no configuration of its own.
package gitx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/a-Fig/murmur/internal/brand"
	"github.com/a-Fig/murmur/internal/logfile"
	"github.com/a-Fig/murmur/internal/proc"
	"github.com/a-Fig/murmur/internal/termtext"
)

// Git runs commands against one repository's git directory.
type Git struct {
	// Dir is passed as --git-dir, so no command it runs can read or write a working tree or an
	// index. Humans and agents are editing the working tree at the same moment. Nor does any run
	// the clone's hooks (see dirArgs).
	Dir string
	// Env is added to the environment of every command, such as a GIT_INDEX_FILE of the caller's
	// own, so that building a tree doesn't use the index the working tree's users share.
	Env []string
	// NoTerminal runs each command with no controlling terminal, so nothing it starts can prompt on
	// the user's: on Unix, in a session of its own (Setsid). GIT_TERMINAL_PROMPT=0 stops git's own
	// prompts but not ssh's, which reads a key's passphrase from /dev/tty; a process with no
	// terminal has no /dev/tty, so ssh fails instead of asking. This leaves the user's
	// core.sshCommand and GIT_SSH_COMMAND as they are, which an `-o BatchMode=yes` would not.
	// SSH_ASKPASS_REQUIRE=never also keeps ssh from opening a window to ask instead.
	// On Windows it does nothing: there git's children already run with no console (hideWindow).
	// For a command run from a terminal that must not wait on anyone, such as join's look at
	// the remote (#830); the daemon runs detached already.
	NoTerminal bool
	// Stderr, if set, gets what each command Run starts prints to stderr as well (RunTree and
	// NewReader leave it out), as a push's lines from the remote ("remote: ..."), which a command
	// that succeeds otherwise leaves unread.
	Stderr io.Writer
}

// Error is a failed git command, with what it printed to stderr. Error() gives that text cleaned
// for a terminal, as a remote chooses its "remote:" lines (#1332), and with the user and password,
// the query and the fragment taken out of any URL (logfile.Redact), as git prints a remote's URL as
// it was typed. Stderr and Args keep what git printed and ran, for code that reads them.
type Error struct {
	Args   []string
	Stderr string
	Err    error
}

func (e *Error) Error() string {
	msg := strings.TrimSpace(termtext.Clean(e.Stderr))
	if msg == "" {
		msg = e.Err.Error()
	}
	// Clean first: a control character inside a URL would otherwise split it, and the pattern
	// would miss it once the character was gone. Redact adds none.
	return logfile.Redact(termtext.Clean(fmt.Sprintf("git %s: %s", strings.Join(e.Args, " "), msg)))
}

func (e *Error) Unwrap() error { return e.Err }

// NoRepo is the error for err, which git gave when asked for the repository containing dir: that
// there is none, if that is what git said, and otherwise what git said. A config git can't read, or
// a repository another user owns, fails the same command (#1695).
func NoRepo(dir string, err error) error {
	var ge *Error
	if errors.As(err, &ge) && strings.Contains(ge.Stderr, "not a git repository") {
		return fmt.Errorf("not inside a git repository (%s)", dir)
	}
	return fmt.Errorf("git can't open the repository (%s): %w", dir, err)
}

// Run runs git with the given stdin and returns its stdout.
func (g Git) Run(ctx context.Context, stdin string, args ...string) (string, error) {
	return run(ctx, "", stdin, g.Env, g.NoTerminal, g.Stderr, append(g.dirArgs(), args...)...)
}

// dirArgs are the options every command run against Dir starts with: Dir itself, and a hooks
// directory that nothing creates, so no command runs the clone's hooks (#950). Writing a bus ref
// runs the reference-transaction hook, and a hook can do anything to the checkout people are
// working in, or take seconds on every message. The directory is under Murmur's own state
// directory, which only Murmur would write to; on Windows that also avoids what /dev/null becomes.
// The few commands that want the user's hooks, such as `mur init`'s fast-forward, go through RunIn.
// Hooks defined in config (hook.<name>.command), which git has planned, would not be stopped by
// this; git 2.53 has none.
func (g Git) dirArgs() []string {
	dir := g.Dir
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	return []string{"--git-dir=" + g.Dir, "-c", "core.hooksPath=" + filepath.Join(dir, brand.StateDir, "no-hooks")}
}

// RunIn runs git in a working directory. It is for the few reads that need one, such as finding
// a repository or a session's current branch. The one write that goes through it is `mur init`
// fast-forwarding the checkout it was run in, which a person asked for.
func RunIn(ctx context.Context, dir string, args ...string) (string, error) {
	return run(ctx, dir, "", nil, false, nil, args...)
}

// startLimit is how long git may take to start (proc.StartWithin). It takes milliseconds: under the
// race detector, with twelve starting at once, never over 0.7 s (#217).
const startLimit = 10 * time.Second

// lateSafe are the git commands whose start, if it hangs, is given up on, and the command tried
// once more (#217). Run late, after the caller has moved on, each is harmless: it reads, writes an
// object nothing names yet, or (fetch) brings the remote's refs as they are when it runs. Any other
// command waits for its start, however long, as one run late could undo what came after it: a
// push or an update-ref carries a value that would overwrite a newer one, and a presence pushed
// late would bring back a device that had said goodbye.
var lateSafe = map[string]bool{
	"cat-file": true, "commit-tree": true, "fetch": true, "for-each-ref": true, "hash-object": true,
	"log": true, "ls-remote": true, "merge-base": true, "mktree": true, "rev-list": true,
	"rev-parse": true, "show-ref": true,
}

// subcommand is the git command args run, after git's own options (--git-dir=..., -c name=value).
func subcommand(args []string) string {
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "-c" || a == "-C":
			i++
		case strings.HasPrefix(a, "-"):
		default:
			return a
		}
	}
	return ""
}

// Observe, if set, is told of every git that ran: its command, when it started and how long it
// took. Nil outside tests; the daemon's tests set it to say, when a wait gives up, whether git was
// slow (#513).
var Observe func(subcommand string, start time.Time, took time.Duration)

func run(ctx context.Context, dir, stdin string, env []string, noTerminal bool, stderr io.Writer, args ...string) (string, error) {
	if Observe != nil {
		began := time.Now()
		defer func() { Observe(subcommand(args), began, time.Since(began)) }()
	}
	out, err := runOnce(ctx, dir, stdin, env, noTerminal, stderr, args...)
	if errors.Is(err, proc.ErrStartHung) && ctx.Err() == nil {
		out, err = runOnce(ctx, dir, stdin, env, noTerminal, stderr, args...)
	}
	return out, err
}

func runOnce(ctx context.Context, dir, stdin string, env []string, noTerminal bool, stderr io.Writer, args ...string) (string, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", args...)
	// A git killed outright can leave a ref's .lock file behind, and every later write to that
	// ref fails until it is removed. Where the platform allows, interrupt it instead, so git
	// removes its own locks, and kill it only if it hasn't exited soon after.
	if interrupt != nil {
		cmd.Cancel = func() error { return interrupt(cmd.Process) }
	}
	// Without a WaitDelay, Wait also waits for grandchildren (git-remote-https, ssh) that hold
	// the output pipes, so even a killed git could keep its caller blocked.
	cmd.WaitDelay = 5 * time.Second
	cmd.Dir = dir
	// The daemon runs detached, with nobody to answer a prompt: fail instead of waiting.
	cmd.Env = append(append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GCM_INTERACTIVE=never"), env...)
	hideWindow(cmd)
	if noTerminal {
		noControllingTerminal(cmd)
	}
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if stderr != nil {
		cmd.Stderr = io.MultiWriter(&errb, stderr)
	}
	start := cmd.Start
	if lateSafe[subcommand(args)] {
		start = func() error { return proc.StartWithin(cmd, startLimit, cancel) }
	}
	if err := start(); err != nil {
		return "", &Error{Args: args, Err: err}
	}
	if err := cmd.Wait(); err != nil {
		return out.String(), &Error{Args: args, Stderr: errb.String(), Err: err}
	}
	return out.String(), nil
}
