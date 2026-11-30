package attrib_test

// Cases written to grade three builds of this package (2026-10-29), kept because they pin real
// behaviour: many refs, clocks, rewrites, stash, detached and unborn HEADs, shallow clones and
// read-only snapshots.

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/a-Fig/murmur/internal/attrib"
)

// run takes Head before and after action and returns what NewCommits credits.
func run(t testing.TB, dir string, action func()) (before, after attrib.Ref, got []attrib.Commit) {
	t.Helper()
	before = head(t, dir)
	action()
	after = head(t, dir)
	got, err := attrib.NewCommits(context.Background(), dir, before, after)
	if err != nil {
		t.Fatalf("NewCommits: %s", err)
	}
	return before, after, got
}

func subjects(cs []attrib.Commit) []string {
	var s []string
	for _, c := range cs {
		s = append(s, c.Subject)
	}
	return s
}

func wantSubjects(t testing.TB, got []attrib.Commit, want ...string) {
	t.Helper()
	if g, w := strings.Join(subjects(got), "|"), strings.Join(want, "|"); g != w {
		t.Errorf("credited %q, want %q", subjects(got), want)
	}
}

// fastImport writes n hour-old empty commits onto refs/heads/main in one process, and, when
// refFor is set, a ref at each: a branch, or an annotated tag when annotated is true.
func fastImport(t testing.TB, dir string, n int, refFor func(i int) string, annotated bool) {
	t.Helper()
	ts := time.Now().Add(-time.Hour).Unix()
	var b strings.Builder
	for i := 1; i <= n; i++ {
		msg := fmt.Sprintf("old %d\n", i)
		fmt.Fprintf(&b, "commit refs/heads/main\nmark :%d\ncommitter U <u@example.invalid> %d +0000\ndata %d\n%s\n", i, ts, len(msg), msg)
	}
	if refFor != nil {
		for i := 1; i <= n; i++ {
			if annotated {
				fmt.Fprintf(&b, "tag %s\nfrom :%d\ntagger U <u@example.invalid> %d +0000\ndata 2\nt\n\n", refFor(i), i, ts)
			} else {
				fmt.Fprintf(&b, "reset %s\nfrom :%d\n\n", refFor(i), i)
			}
		}
	}
	gitIn(t, dir, b.String(), nil, "fast-import", "--quiet")
}

// An amend that changes nothing, in the same second as the original, rebuilds the same object.
func TestAmendNoChangeSameSecond(t *testing.T) {
	t.Run("original made earlier", func(t *testing.T) {
		d := repo(t)
		commitAt(t, d, "base", hourAgo())
		same := dated(time.Now())
		orig := commitAt(t, d, "draft", same)
		before, after, got := run(t, d, func() { gitEnv(t, d, same, "commit", "-q", "--amend", "--allow-empty", "--no-edit") })
		if after.SHA != orig || before.SHA != orig {
			t.Fatalf("amend made a new object: %s -> %s", orig, after.SHA)
		}
		wantSubjects(t, got)
	})
	t.Run("original made by the command", func(t *testing.T) {
		d := repo(t)
		commitAt(t, d, "base", hourAgo())
		same := dated(time.Now())
		_, _, got := run(t, d, func() {
			commitAt(t, d, "draft", same)
			gitEnv(t, d, same, "commit", "-q", "--amend", "--allow-empty", "--no-edit")
		})
		wantSubjects(t, got, "draft")
	})
}

// Rebasing commits a remote-tracking branch already reaches: the rewrites are new objects with
// new committer dates, so they are credited; the originals and the new base are not.
func TestRebaseOfPushedCommits(t *testing.T) {
	root := t.TempDir()
	origin := filepath.Join(root, "origin.git")
	git(t, root, "init", "-q", "--bare", "-b", "main", origin)
	d := filepath.Join(root, "dev")
	git(t, root, "clone", "-q", origin, d)
	commitAt(t, d, "base", hourAgo())
	git(t, d, "push", "-q", "origin", "main")
	git(t, d, "checkout", "-q", "-b", "feature")
	f1 := commitAt(t, d, "f1", hourAgo())
	f2 := commitAt(t, d, "f2", hourAgo())
	git(t, d, "push", "-q", "-u", "origin", "feature")
	git(t, d, "checkout", "-q", "main")
	commitAt(t, d, "main-2", hourAgo())
	git(t, d, "push", "-q", "origin", "main")
	git(t, d, "checkout", "-q", "feature")
	_, after, got := run(t, d, func() {
		git(t, d, "rebase", "-q", "--keep-empty", "main")
		git(t, d, "push", "-q", "--force", "origin", "feature")
	})
	wantSubjects(t, got, "f1", "f2")
	for _, c := range got {
		if c.SHA == f1 || c.SHA == f2 {
			t.Errorf("credited the pushed original %s", c.SHA)
		}
	}
	if len(got) == 2 && got[1].SHA != after.SHA {
		t.Errorf("last credited %s, want HEAD %s", got[1].SHA, after.SHA)
	}
}

// Stash writes commits under refs/stash, none reachable from HEAD.
func TestStashAndPop(t *testing.T) {
	d := repo(t)
	if err := os.WriteFile(filepath.Join(d, "f.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, d, "add", "f.txt")
	commitAt(t, d, "base", hourAgo())
	os.WriteFile(filepath.Join(d, "f.txt"), []byte("two\n"), 0o644)
	os.WriteFile(filepath.Join(d, "untracked.txt"), []byte("u\n"), 0o644)
	_, _, got := run(t, d, func() {
		git(t, d, "stash", "push", "-q", "-u")
		if git(t, d, "rev-parse", "--verify", "-q", "refs/stash") == "" {
			t.Fatal("stash made no commit")
		}
		git(t, d, "stash", "pop", "-q")
	})
	wantSubjects(t, got)
	// A stash left in place is no different.
	_, _, got = run(t, d, func() { git(t, d, "stash", "push", "-q", "-u") })
	wantSubjects(t, got)
}

// A detached HEAD that moves back: to an ancestor, which rule 2 drops, and to a commit no ref
// reaches any more, which only rule 3 drops.
func TestDetachedMovesToOldCommit(t *testing.T) {
	d := repo(t)
	commitAt(t, d, "c1", hourAgo())
	commitAt(t, d, "c2", hourAgo())
	commitAt(t, d, "c3", hourAgo())
	orphaned := commitAt(t, d, "orphaned", hourAgo())
	git(t, d, "reset", "-q", "--hard", "HEAD~1")
	git(t, d, "checkout", "-q", "--detach")
	_, after, got := run(t, d, func() { git(t, d, "checkout", "-q", "--detach", "HEAD~2") })
	if after.Branch != "" {
		t.Fatalf("Branch = %q, want detached", after.Branch)
	}
	wantSubjects(t, got)
	_, _, got = run(t, d, func() { git(t, d, "checkout", "-q", "--detach", orphaned) })
	wantSubjects(t, got)
}

// Commits on a detached HEAD that no ref reaches, made in the same second as the snapshot: only
// before's own SHA keeps the earlier one from being credited to the next command.
func TestDetachedCommitsNoRefReaches(t *testing.T) {
	d := repo(t)
	commitAt(t, d, "base", hourAgo())
	git(t, d, "checkout", "-q", "--detach")
	now := dated(time.Now())
	commitAt(t, d, "earlier", now)
	_, _, got := run(t, d, func() { commitAt(t, d, "later", now) })
	wantSubjects(t, got, "later")
}

type fileState struct {
	sum   [32]byte
	mod   time.Time
	mode  fs.FileMode
	isDir bool
}

// snapshot records every path under dir, .git included, and each file's bytes and modification
// time.
func snapshot(t testing.TB, dir string) map[string]fileState {
	t.Helper()
	m := map[string]fileState{}
	err := filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		if e.IsDir() {
			// A directory's time on Windows comes from its parent's index, updated lazily, so
			// it can change between two reads with no write; created or removed entries show
			// up below as paths anyway.
			m[rel] = fileState{isDir: true}
			return nil
		}
		info, err := os.Lstat(p)
		if err != nil {
			return err
		}
		f := fileState{mod: info.ModTime(), mode: info.Mode()}
		{
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			f.sum = sha256.Sum256(b)
		}
		m[rel] = f
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// Head and NewCommits run while someone else is editing: staged, unstaged and untracked changes,
// with a file rewritten in the same second as the index, which a refresh would rewrite.
func TestReadOnlyWithUncommittedChanges(t *testing.T) {
	for _, linked := range []bool{false, true} {
		t.Run(fmt.Sprintf("linked=%v", linked), func(t *testing.T) {
			d := repo(t)
			for _, f := range []string{"a.txt", "b.txt"} {
				os.WriteFile(filepath.Join(d, f), []byte(f+"\n"), 0o644)
			}
			git(t, d, "add", ".")
			commitAt(t, d, "base", hourAgo())
			wt := d
			if linked {
				wt = filepath.Join(t.TempDir(), "wt")
				git(t, d, "worktree", "add", "-q", "-b", "side", wt)
			}
			os.WriteFile(filepath.Join(wt, "a.txt"), []byte("staged\n"), 0o644)
			git(t, wt, "add", "a.txt")
			os.WriteFile(filepath.Join(wt, "a.txt"), []byte("unstaged\n"), 0o644)
			os.WriteFile(filepath.Join(wt, "b.txt"), []byte("B.txt\n"), 0o644) // same size, racy
			os.WriteFile(filepath.Join(wt, "new.txt"), []byte("untracked\n"), 0o644)
			repoBefore, wtBefore := snapshot(t, d), snapshot(t, wt)
			before := head(t, wt)
			after := head(t, wt)
			if _, err := attrib.NewCommits(context.Background(), wt, before, after); err != nil {
				t.Fatal(err)
			}
			for name, pair := range map[string][2]map[string]fileState{
				"repository": {repoBefore, snapshot(t, d)},
				"worktree":   {wtBefore, snapshot(t, wt)},
			} {
				was, now := pair[0], pair[1]
				for p, f := range was {
					if g, ok := now[p]; !ok {
						t.Errorf("%s: %s removed", name, p)
					} else if g != f {
						t.Errorf("%s: %s changed", name, p)
					}
				}
				for p := range now {
					if _, ok := was[p]; !ok {
						t.Errorf("%s: %s created", name, p)
					}
				}
			}
		})
	}
}

// A linked worktree on an orphan branch is unborn; its first commit is credited and nothing else.
func TestUnbornLinkedWorktree(t *testing.T) {
	d := repo(t)
	commitAt(t, d, "base", hourAgo())
	commitAt(t, d, "main-2", hourAgo())
	wt := filepath.Join(t.TempDir(), "wt")
	git(t, d, "worktree", "add", "-q", "--detach", wt)
	git(t, wt, "checkout", "-q", "--orphan", "fresh")
	before, after, got := run(t, wt, func() { commit(t, wt, "first") })
	if before.SHA != "" || before.Branch != "fresh" {
		t.Errorf("before = %q on %q, want unborn on fresh", before.SHA, before.Branch)
	}
	wantSubjects(t, got, "first")
	if len(got) == 1 && (got[0].Branch != "fresh" || got[0].SHA != after.SHA) {
		t.Errorf("credited %+v, want HEAD on fresh", got[0])
	}
	if m := head(t, d); m.Branch != "main" {
		t.Errorf("main worktree Branch = %q", m.Branch)
	}
}

// An orphan branch made from a branch with history: its root commit is credited, and switching
// back to the old branch credits nothing.
func TestOrphanBranch(t *testing.T) {
	d := repo(t)
	commitAt(t, d, "c1", hourAgo())
	commitAt(t, d, "c2", hourAgo())
	_, _, got := run(t, d, func() {
		git(t, d, "checkout", "-q", "--orphan", "fresh")
		commit(t, d, "new root")
	})
	wantSubjects(t, got, "new root")
	_, _, got = run(t, d, func() { commit(t, d, "next") })
	wantSubjects(t, got, "next")
	_, _, got = run(t, d, func() { git(t, d, "checkout", "-q", "main") })
	wantSubjects(t, got)
}

// A shallow clone: a commit on it, deepening it while committing, and pulling into it.
func TestShallowClone(t *testing.T) {
	up := repo(t)
	for i := 1; i <= 5; i++ {
		commitAt(t, up, fmt.Sprintf("up %d", i), hourAgo())
	}
	d := filepath.Join(t.TempDir(), "shallow")
	git(t, up, "clone", "-q", "--depth", "1", "file://"+filepath.ToSlash(up), d)
	if git(t, d, "rev-parse", "--is-shallow-repository") != "true" {
		t.Fatal("clone is not shallow")
	}
	_, _, got := run(t, d, func() { commit(t, d, "mine") })
	wantSubjects(t, got, "mine")
	_, _, got = run(t, d, func() {
		git(t, d, "fetch", "-q", "--unshallow")
		commit(t, d, "mine 2")
	})
	wantSubjects(t, got, "mine 2")

	d2 := filepath.Join(t.TempDir(), "shallow2")
	git(t, up, "clone", "-q", "--depth", "1", "file://"+filepath.ToSlash(up), d2)
	commitAt(t, up, "up 6", hourAgo())
	_, _, got = run(t, d2, func() { git(t, d2, "pull", "-q", "--ff-only") })
	wantSubjects(t, got)
}

// Windows caps a command line near 32K characters. 2,000 branches at distinct commits are
// about 82K of "^sha" arguments if every tip goes on the command line.
func TestManyBranches(t *testing.T) {
	d := repo(t)
	fastImport(t, d, 2000, func(i int) string { return fmt.Sprintf("refs/heads/many/b%04d", i) }, false)
	_, _, got := run(t, d, func() { commit(t, d, "new") })
	wantSubjects(t, got, "new")
}

// Release tags are annotated. A repo with 2,000 of them must not make Head slow: it runs before
// and after every shell command an agent runs.
func TestManyAnnotatedTags(t *testing.T) {
	d := repo(t)
	fastImport(t, d, 2000, func(i int) string { return fmt.Sprintf("v0.%d", i) }, true)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	start := time.Now()
	before, err := attrib.Head(ctx, d)
	if err != nil {
		t.Fatalf("Head with 2,000 annotated tags, after %v: %s", time.Since(start), err)
	}
	t.Logf("Head with 2,000 annotated tags took %v", time.Since(start))
	commit(t, d, "new")
	after := head(t, d)
	got, err := attrib.NewCommits(ctx, d, before, after)
	if err != nil {
		t.Fatalf("NewCommits: %s", err)
	}
	wantSubjects(t, got, "new")
}

// A teammate whose clock runs an hour ahead pushes; the command pulls. Rule 3 alone lets the
// fetched commit through, since its date is after the snapshot.
func TestFutureDatedFetch(t *testing.T) {
	t.Run("fast-forward", func(t *testing.T) {
		up := repo(t)
		commitAt(t, up, "base", hourAgo())
		d := filepath.Join(t.TempDir(), "clone")
		git(t, up, "clone", "-q", up, d)
		commitAt(t, up, "from the future", dated(time.Now().Add(time.Hour)))
		_, _, got := run(t, d, func() { git(t, d, "pull", "-q", "--ff-only") })
		wantSubjects(t, got)
	})
	t.Run("merge", func(t *testing.T) {
		up := repo(t)
		commitAt(t, up, "base", hourAgo())
		d := filepath.Join(t.TempDir(), "clone")
		git(t, up, "clone", "-q", up, d)
		commitAt(t, d, "local", hourAgo())
		commitAt(t, up, "from the future", dated(time.Now().Add(time.Hour)))
		_, _, got := run(t, d, func() { git(t, d, "pull", "-q", "--no-rebase", "--no-edit") })
		if len(got) != 1 || !strings.HasPrefix(got[0].Subject, "Merge") {
			t.Errorf("credited %q, want only the merge commit", subjects(got))
		}
	})
}
