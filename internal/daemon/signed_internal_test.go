package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/a-Fig/murmur/internal/bus"
	"github.com/a-Fig/murmur/internal/gitx"
)

// Where this device's sealing begins is saved before anything uses it: a save that fails leaves it
// unchosen, so no event is sealed and no presence says it, and the next try chooses it, as a start
// after a stop between the two would.
func TestWhereSealingBeginsIsSavedFirst(t *testing.T) {
	t.Parallel()
	d, _ := namedDaemon(t)
	ready := func() bool {
		select {
		case <-d.signReady:
			return true
		default:
			return false
		}
	}
	blocked := filepath.Join(d.dir, "state.json.tmp")
	if err := os.MkdirAll(filepath.Join(blocked, "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	d.chooseSigning(context.Background(), "")
	if d.st.SignsAfter != nil || ready() {
		t.Fatalf("with the save failing, it is chosen: %v, ready %v", d.st.SignsAfter, ready())
	}
	if err := os.RemoveAll(blocked); err != nil {
		t.Fatal(err)
	}
	d.chooseSigning(context.Background(), "")
	if d.st.SignsAfter == nil || *d.st.SignsAfter != "" || !ready() {
		t.Fatalf("saved, it is %v, ready %v; want the start of the log", d.st.SignsAfter, ready())
	}
	var saved struct {
		SignsAfter *string `json:"signsAfter"`
	}
	b, err := os.ReadFile(d.statePath())
	if err != nil || json.Unmarshal(b, &saved) != nil || saved.SignsAfter == nil || *saved.SignsAfter != "" {
		t.Fatalf("state.json has %s (%v)", b, err)
	}
}

// chain is a repository with a log of n commits, each on the one before, and their names, oldest
// first; dated is the commit times, oldest first, in seconds since the epoch.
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

// A read of a log is placed against where its device's sealing began, whether or not that commit
// is among those it lists: a read wholly before it takes them all as from before, one past it none,
// and one of a log it isn't on none. Once a read has gone past it, the log isn't asked about again.
func TestAReadIsPlacedAgainstWhereSealingBegan(t *testing.T) {
	t.Parallel()
	repo, c := chain(t, 100, 200, 300, 400, 500)
	_, other := chain(t, 999) // another root: dated apart, or it would be c[0] itself
	const ref = "refs/murmur/mesh/device-0000000a"
	for _, k := range []struct {
		name, after string
		listed      []string
		old         int
		passed      bool
	}{
		{"listed", c[2], []string{c[1], c[2], c[3]}, 1, false},
		{"all before it", c[3], []string{c[0], c[1]}, 1, false},
		{"all after it", c[1], []string{c[3], c[4]}, -1, true},
		{"not on the log", other[0], []string{c[3], c[4]}, -1, false},
		{"not here", strings.Repeat("e", 40), []string{c[3], c[4]}, -1, false},
	} {
		d := &Daemon{repo: repo}
		after := k.after
		ls := &logSeal{key: "k", after: &after, old: -1}
		if err := d.placeSeal(context.Background(), ref, k.listed[len(k.listed)-1], ls, k.listed); err != nil {
			t.Fatalf("%s: %v", k.name, err)
		}
		if ls.old != k.old || (d.sealPassed[ref] == after) != k.passed {
			t.Errorf("%s: the last from before is %d, passed %v; want %d, %v", k.name, ls.old, d.sealPassed[ref] == after, k.old, k.passed)
		}
	}
}

// The page's history places a log's commits against where its device's sealing began by their order
// on the log, not their times: a commit after it, dated before it, is after it.
func TestHistoryPlacesCommitsByTheirLog(t *testing.T) {
	t.Parallel()
	repo, c := chain(t, 100, 200, 300, 50, 400)
	const dev = "device-0000000a"
	after := c[2]
	h := &historySeal{key: map[string]string{dev: "k"}, after: map[string]*string{dev: &after}, newer: map[string]bool{}}
	if err := h.place(context.Background(), repo, map[string]string{c[4]: dev}, 100); err != nil {
		t.Fatal(err)
	}
	for i, want := range []bool{true, true, true, false, false} {
		if got := h.take(bus.Commit{SHA: c[i], Message: "event\n\n{}\n"}, dev); got != want {
			t.Errorf("an unsealed commit %d on the log, where sealing began after commit 2: shown %v, want %v", i, got, want)
		}
	}
}
