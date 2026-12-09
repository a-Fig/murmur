package bus_test

import (
	"context"
	"os/exec"
	"strings"
	"testing"

	"github.com/a-Fig/murmur/internal/bus"
)

// writeRaw writes a commit object as given, checked by nothing, and returns its SHA.
func writeRaw(t *testing.T, r *bus.Repo, raw string) string {
	t.Helper()
	cmd := exec.Command("git", "--git-dir="+r.Git.Dir, "hash-object", "-t", "commit", "-w", "--literally", "--stdin")
	cmd.Stdin = strings.NewReader(raw)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("writing a commit by hand: %v", err)
	}
	return strings.TrimSpace(string(out))
}

// A commit's parents are the ones git walks: the parent lines straight after the tree line, and no
// parent line later in the header. So an event sealed after a commit holds only where git has it
// after that commit, and a parent line put later in the header can't move it there.
func TestACommitsParentsAreTheOnesGitWalks(t *testing.T) {
	readWays(t, func(t *testing.T, r *bus.Repo) {
		ctx := context.Background()
		const dev, ref = "dev-0001", "refs/murmur/mesh/dev-0001"
		a, b := chain(t, r, "", "a")[0], chain(t, r, "", "b")[0]
		e := bus.Event{V: bus.Version, ID: bus.NewID(), Type: bus.Message, From: dev + "/s", To: "*", Subject: "hi"}
		msg, err := bus.EncodeSealedEvent(e, bus.EventSubject, bus.NewSignKey(), dev, ref, a)
		if err != nil {
			t.Fatal(err)
		}
		empty := emptyTree(t, r)
		tree := "tree " + empty + "\n"
		who := "author a <a@example.invalid> 1700000000 +0000\ncommitter c <c@example.invalid> 1700000001 +0000\n"
		for _, c := range []struct {
			what, raw string
			sealed    bool
		}{
			{"its parent where git reads it", tree + "parent " + a + "\n" + who, true},
			{"a parent line after the committer, and none before", tree + who + "parent " + a + "\n", false},
			{"another parent first, and this one later", tree + "parent " + b + "\n" + who + "parent " + a + "\n", false},
			{"two parents, this one first", tree + "parent " + a + "\nparent " + b + "\n" + who, true},
			{"its parent in upper case, which git reads too (#1498)", "tree " + strings.ToUpper(empty) + "\nparent " + strings.ToUpper(a) + "\n" + who, true},
		} {
			sha := writeRaw(t, r, c.raw+"\n"+msg)
			out, err := exec.Command("git", "--git-dir="+r.Git.Dir, "rev-list", "--parents", "-1", sha).Output()
			if err != nil {
				t.Fatalf("%s: rev-list: %v", c.what, err)
			}
			gits := strings.Fields(string(out))[1:]
			got, err := r.ReadCommit(ctx, sha, bus.MaxRecord)
			if err != nil {
				t.Fatalf("%s: %v", c.what, err)
			}
			wantParent := ""
			if len(gits) > 0 {
				wantParent = gits[0]
			}
			if got.Parent != wantParent || got.Merge != (len(gits) > 1) {
				t.Errorf("%s: parent %q, merge %v; git has %v", c.what, got.Parent, got.Merge, gits)
			}
			if st, _ := bus.OpenEventSeal(got.Message, ref, got.Parent); (st == bus.Sealed) != c.sealed {
				t.Errorf("%s: seal %v, want sealed %v", c.what, st, c.sealed)
			}
		}
	})
}

// A commit is read whole, by its length, NUL and all, so nothing after a sealed record is cut
// away unseen; and a commit git can't parse comes back with no message, beside the others read
// with it, not as an error that loses them.
func TestCommitsAreReadWholeAndABadOneAlone(t *testing.T) {
	readWays(t, func(t *testing.T, r *bus.Repo) {
		ctx := context.Background()
		const dev, ref = "dev-0001", "refs/murmur/mesh/dev-0001"
		e := bus.Event{V: bus.Version, ID: bus.NewID(), Type: bus.Message, From: dev + "/s", To: "*", Subject: "hi"}
		msg, err := bus.EncodeSealedEvent(e, bus.EventSubject, bus.NewSignKey(), dev, ref, "")
		if err != nil {
			t.Fatal(err)
		}
		tree := "tree " + emptyTree(t, r) + "\n"
		who := "author a <a@example.invalid> 1700000000 +0000\ncommitter c <c@example.invalid> 1700000001 +0000\n"
		good := chain(t, r, "", msg)[0]
		tail := msg + "\x00more\x1eafter\n"
		cut := writeRaw(t, r, tree+who+"\n"+tail)
		badParent := writeRaw(t, r, tree+"parent nope\n"+who+"\n"+msg)
		noTree := writeRaw(t, r, who+"\n"+msg)

		got, err := r.ReadCommits(ctx, []string{good, cut, badParent, noTree}, bus.MaxRecord)
		if err != nil {
			t.Fatal(err)
		}
		if got[0].Message != msg {
			t.Errorf("the good commit read %q", got[0].Message)
		}
		if got[1].Message != tail {
			t.Errorf("the one with a NUL read %q, holds %q", got[1].Message, tail)
		}
		if st, _ := bus.OpenEventSeal(got[1].Message, ref, got[1].Parent); st == bus.Sealed {
			t.Errorf("a sealed record with more after it read as sealed")
		}
		for i, what := range map[int]string{2: "a bad parent", 3: "no tree"} {
			if c := got[i]; c.SHA == "" || c.Message != "" || c.Parent != "" || c.Merge {
				t.Errorf("%s: read %+v", what, c)
			}
		}
	})
}
