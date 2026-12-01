package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/a-Fig/murmur/internal/proto"
)

// A daemon outlives the command that started it, so git's repository variables (GIT_DIR and the
// rest, which git sets for hooks and `rebase --exec`) must not stay in its environment (#1369).
// The tests below run a real daemon. `git` on its PATH is a copy of this test binary that writes
// the variables it was run with, and its parent's pid, to a file, and then runs the real git.

const (
	shimLogEnv  = "MURMUR_TEST_GITSHIM_LOG"
	shimRealEnv = "MURMUR_TEST_GITSHIM_REAL"
)

// gitShim is the stand-in git: it notes the GIT_ variables it was given and runs the real one.
func gitShim() {
	var b strings.Builder
	fmt.Fprintf(&b, "ppid=%d", os.Getppid())
	for _, kv := range os.Environ() {
		if name, _, _ := strings.Cut(kv, "="); strings.HasPrefix(strings.ToUpper(name), "GIT_") {
			fmt.Fprintf(&b, "\t%s", kv)
		}
	}
	if f, err := os.OpenFile(os.Getenv(shimLogEnv), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
		fmt.Fprintln(f, b.String())
		f.Close()
	}
	cmd := exec.Command(os.Getenv(shimRealEnv), os.Args[1:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			os.Exit(ee.ExitCode())
		}
		os.Exit(127)
	}
	os.Exit(0)
}

// withGitShim puts the stand-in git first on PATH for the box's commands, and returns the file it
// logs to.
func (b *box) withGitShim(t *testing.T) string {
	t.Helper()
	real, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git")
	}
	dir := filepath.Join(b.root, "gitshim")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := copyFile(b.mur, filepath.Join(dir, exeName("git"))); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(b.root, "git.log")
	// Built with -race, each stand-in git would wait a second as it exits.
	b.extraEnv = append(b.extraEnv, shimLogEnv+"="+log, shimRealEnv+"="+real, "GORACE=atexit_sleep_ms=0",
		"PATH="+dir+string(os.PathListSeparator)+filepath.Dir(b.mur)+string(os.PathListSeparator)+os.Getenv("PATH"))
	return log
}

// daemonPID is the pid in the clone's daemon.json, without showing the file.
func daemonPID(clone string) int {
	data, err := os.ReadFile(filepath.Join(clone, ".git", "murmur", "daemon.json"))
	if err != nil {
		return 0
	}
	var info proto.Info
	if json.Unmarshal(data, &info) != nil {
		return 0
	}
	return info.PID
}

// gitsOf is the stand-in git's runs whose parent is pid, as the variables each had.
func gitsOf(log string, pid int) []map[string]string {
	data, _ := os.ReadFile(log)
	var runs []map[string]string
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Split(strings.TrimSpace(line), "\t")
		if fields[0] != "ppid="+strconv.Itoa(pid) {
			continue
		}
		vars := map[string]string{}
		for _, kv := range fields[1:] {
			k, v, _ := strings.Cut(kv, "=")
			vars[strings.ToUpper(k)] = v
		}
		runs = append(runs, vars)
	}
	return runs
}

// A daemon a command starts while git's repository variables are set has none of them, nor does
// the git it runs, and it keeps the settings a person sets on purpose.
func TestADaemonStartedWithGitsRepositoryVariablesHasNoneOfThem(t *testing.T) {
	b := newBox(t)
	log := b.withGitShim(t)
	b.mustRun(b.clone, "init")
	b.mustRun(b.clone, "join")
	b.mustRun(b.clone, "stop")
	os.Remove(log)

	index := filepath.Join(b.root, "not-this-one.index")
	b.extraEnv = append(b.extraEnv,
		"GIT_DIR="+filepath.Join(b.clone, ".git"), "GIT_INDEX_FILE="+index,
		"GIT_CONFIG_PARAMETERS='murmur.testmarker=hook'", "GIT_PREFIX=sub/", "GIT_NAMESPACE=elsewhere",
		"GIT_QUARANTINE_PATH="+filepath.Join(b.root, "quarantine"),
		"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=murmur.kept", "GIT_CONFIG_VALUE_0=yes",
		"GIT_SSH_COMMAND=ssh -o StrictHostKeyChecking=yes",
		"T3CODE_THREAD_ID=thread-1369a", "T3CODE_CLI_PATH="+filepath.Join(b.root, "t3"))
	b.mustRun(b.clone, "who") // starts the daemon, in a clone that has joined
	var pid int
	var runs []map[string]string
	eventually(t, "the daemon to run a git", func() bool {
		pid = daemonPID(b.clone)
		runs = gitsOf(log, pid)
		return pid != 0 && len(runs) > 0
	})
	for _, run := range runs {
		for _, name := range []string{"GIT_DIR", "GIT_CONFIG_PARAMETERS", "GIT_PREFIX", "GIT_NAMESPACE", "GIT_QUARANTINE_PATH"} {
			if v, ok := run[name]; ok {
				t.Errorf("the daemon's git has %s=%q", name, v)
			}
		}
		// Its own commands may set an index of their own, never the starter's.
		if run["GIT_INDEX_FILE"] == index {
			t.Errorf("the daemon's git has the starter's GIT_INDEX_FILE")
		}
		for name, want := range map[string]string{"GIT_CONFIG_COUNT": "1", "GIT_CONFIG_KEY_0": "murmur.kept",
			"GIT_CONFIG_VALUE_0": "yes", "GIT_SSH_COMMAND": "ssh -o StrictHostKeyChecking=yes"} {
			if run[name] != want {
				t.Errorf("the daemon's git has %s=%q, want %q", name, run[name], want)
			}
		}
	}
	t.Logf("checked %d git runs by the daemon (pid %d)", len(runs), pid)
}

// The daemon answers for the clone it was started for, and for each session's own branch, even
// when the environment it was handed names another repository: an older daemon restarting onto an
// update passes its own on, and so does a hook that starts one. A daemon typed by hand, with the
// clone left to git, still finds the one GIT_DIR names.
func TestADaemonKeepsItsCloneAndSessionBranchesWhenGitDirNamesAnotherRepository(t *testing.T) {
	b := newBox(t)
	b.mustRun(b.clone, "init")
	b.mustRun(b.clone, "join")
	b.mustRun(b.clone, "stop")

	other := filepath.Join(b.root, "other")
	git(t, b.root, "init", "-q", "--initial-branch=other-branch", other)
	git(t, other, "commit", "-q", "--allow-empty", "-m", "other")
	wt := filepath.Join(b.root, "wt")
	git(t, b.clone, "worktree", "add", "-q", "-b", "feature-x", wt)

	gitDir := filepath.Join(b.clone, ".git")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	daemon := exec.CommandContext(ctx, b.mur, "daemon", "-C", b.clone, "--git-dir", gitDir, "--log", filepath.Join(b.root, "daemon.log"))
	daemon.Env = append(b.env(), "GIT_DIR="+filepath.Join(other, ".git"), "GIT_WORK_TREE="+other)
	if err := daemon.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { daemon.Wait(); close(done) }()
	stopped := false
	stop := func() {
		if !stopped {
			stopped = true
			stopDaemon(b.clone)
			cancel()
			<-done
		}
	}
	defer stop()
	eventually(t, "the daemon", func() bool { return daemonPID(b.clone) == daemon.Process.Pid })

	// A session working in the other worktree is on feature-x, not on the other repository's branch.
	b.extraEnv = []string{"T3CODE_THREAD_ID=thread-1369", "T3CODE_CLI_PATH=" + filepath.Join(b.root, "t3")}
	b.mustRun(wt, "status", "checking", "the", "branch")
	var who string
	eventually(t, "who to show the session on feature-x", func() bool {
		who = b.mustRun(wt, "who")
		return strings.Contains(who, "feature-x")
	})
	if strings.Contains(who, "other-branch") {
		t.Errorf("who shows the other repository's branch:\n%s", who)
	}
	stop()

	// By hand, with GIT_DIR, no --git-dir and a folder that is no repository: git's answer, as before.
	manual := exec.Command(b.mur, "daemon", "-C", b.root, "--log", filepath.Join(b.root, "manual.log"))
	manual.Env = append(b.env(), "GIT_DIR="+gitDir)
	if err := manual.Start(); err != nil {
		t.Fatal(err)
	}
	mdone := make(chan struct{})
	go func() { manual.Wait(); close(mdone) }()
	defer func() { stopDaemon(b.clone); <-mdone }()
	eventually(t, "the daemon started by hand, for the clone GIT_DIR names", func() bool {
		return daemonPID(b.clone) == manual.Process.Pid
	})
}
