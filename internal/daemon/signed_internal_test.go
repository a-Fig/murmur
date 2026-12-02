package daemon

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/a-Fig/murmur/internal/bus"
	"github.com/a-Fig/murmur/internal/gitx"
)

// chain is a repository with a log of commits, each on the one before, and their names, oldest
// first; dated is the commit times, oldest first, in seconds after a fixed time.
func chain(t *testing.T, dated ...int) (*bus.Repo, []string) {
	t.Helper()
	dir := t.TempDir()
	runGit(t, dir, "init", "-q")
	tree := strings.TrimSpace(runGit(t, dir, "hash-object", "-t", "tree", "-w", "--stdin"))
	var shas []string
	for i, at := range dated {
		args := []string{"-c", "user.name=t", "-c", "user.email=t@example.com", "commit-tree", tree, "-m", fmt.Sprintf("c%d", i)}
		if i > 0 {
			args = append(args, "-p", shas[i-1])
		}
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), fmt.Sprintf("GIT_COMMITTER_DATE=%d +0000", 1700000000+at), fmt.Sprintf("GIT_AUTHOR_DATE=%d +0000", 1700000000+at))
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		shas = append(shas, strings.TrimSpace(string(out)))
	}
	return &bus.Repo{Git: gitx.Git{Dir: filepath.Join(dir, ".git")}}, shas
}

// The page's history takes an unsealed commit of a log only if it is the tip the policy recorded or
// one before it, by the log's first parents, not by commit times: a commit after it, dated before
// it, is after it. A cursor before it reads as before it. A log the recorded tip isn't on has none
// from before.
func TestHistoryPlacesCommitsByTheirLog(t *testing.T) {
	t.Parallel()
	repo, c := chain(t, 100, 200, 300, 50, 400)
	const dev = "device-0000000a"
	for _, k := range []struct {
		name, cursor string
		tip          string
		want         []bool
	}{
		{"on the log", c[4], c[2], []bool{true, true, true, false, false}},
		{"a cursor before it", c[1], c[2], []bool{true, true, false, false, false}},
		{"not on it", c[4], strings.Repeat("e", 40), []bool{false, false, false, false, false}},
	} {
		h := &historySeal{on: true, key: map[string]string{dev: "k"}, tip: map[string]string{dev: k.tip}, old: map[string]bool{}}
		if err := h.place(context.Background(), repo, map[string]string{k.cursor: dev}, 100); err != nil {
			t.Fatal(err)
		}
		for i, want := range k.want {
			if got := h.take(bus.Commit{SHA: c[i], Message: "event\n\n{}\n"}, dev); got != want {
				t.Errorf("%s: unsealed commit %d: shown %v, want %v", k.name, i, got, want)
			}
		}
		if h.take(bus.Commit{SHA: c[0], Message: "event\n\n{}\n", Merge: true}, dev) {
			t.Errorf("%s: a merge is shown", k.name)
		}
	}
}
