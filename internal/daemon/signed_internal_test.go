package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/a-Fig/murmur/internal/brand"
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

func TestSigningTipCapPrioritizesKnownDevices(t *testing.T) {
	t.Parallel()
	const self, pinned, recent, invalid = "owner-0001", "pinned-0001", "recent-0001", "invalid-0001"
	tip := strings.Repeat("a", 40)
	d := &Daemon{
		device: self,
		ownTip: strings.Repeat("b", 40),
		known: map[string]string{
			brand.MeshPrefix + pinned:     tip,
			brand.MeshPrefix + recent:     tip,
			brand.MeshPrefix + invalid:    "not-an-object",
			brand.MeshPrefix + brand.Name: tip,
		},
		peers: map[string]*peer{recent: {lastChange: time.Now()}},
		st:    state{Pins: map[string]*keyPin{pinned: {}}},
	}
	for i := range maxSignedTips {
		d.known[fmt.Sprintf("%sunseen-%04d", brand.MeshPrefix, i)] = tip
	}
	tips := d.signedTipsLocked()
	if len(tips) != maxSignedTips {
		t.Errorf("got %d signing tips, want %d", len(tips), maxSignedTips)
	}
	if tips[self] != d.ownTip || tips[pinned] != tip || tips[recent] != tip || tips["unseen-0000"] != tip {
		t.Error("the cutoff should keep the owner's tip, known devices and room for unseen logs")
	}
	if tips[invalid] != "" || tips[brand.Name] != "" || tips["unseen-0999"] != "" {
		t.Error("invalid tips and logs past the cap should be excluded")
	}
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

// A look along a log reads it newest first, a page at a time, from where it got to, a restart
// included, and keeps the oldest sealed commit of the first page that holds one. While it isn't
// done, an unsealed event on the log waits; once it is, one after that commit is refused.
func TestALookGoesOnFromWhereItGotAndHoldsUnsealedEvents(t *testing.T) {
	const dev = "device-0a0a0a0a"
	ref := brand.MeshPrefix + dev
	key := bus.NewSignKey()
	event := func(subject string) bus.Event {
		return bus.Event{V: bus.Version, ID: bus.NewID(), Type: bus.Message, From: bus.Addr(dev, "s0"), To: "*",
			At: time.Now().UTC(), Subject: subject}
	}
	sealed, err := bus.EncodeSealedEvent(event("sealed"), bus.EventSubject, key, dev, ref, "")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	runGit(t, dir, "init", "-q")
	var b strings.Builder
	commit := func(at int, msg string) {
		fmt.Fprintf(&b, "commit refs/heads/log\ncommitter t <t@example.com> %d +0000\ndata %d\n%s\n", 1700000000+at, len(msg), msg)
	}
	commit(0, sealed)
	for i := 1; i <= 2*signsPage+200; i++ {
		commit(i, fmt.Sprintf("note %d\n", i))
	}
	cmd := exec.Command("git", "fast-import", "--quiet")
	cmd.Dir, cmd.Stdin = dir, strings.NewReader(b.String())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	shas := strings.Fields(runGit(t, dir, "rev-list", "--first-parent", "refs/heads/log")) // newest first
	repo := &bus.Repo{Git: gitx.Git{Dir: filepath.Join(dir, ".git")}}
	daemonAt := func(st state) *Daemon {
		return &Daemon{dir: t.TempDir(), log: log.New(io.Discard, "", 0), repo: repo, maxRecord: bus.MaxRecord,
			refused: map[string]time.Time{}, st: st}
	}
	d := daemonAt(state{Pins: map[string]*keyPin{dev: {Sign: bus.SignPublic(key)}}})
	d.learnSignsLocked(dev, shas[0], true)
	unsealed, err := bus.Encode(event("unsealed"), bus.EventSubject)
	if err != nil {
		t.Fatal(err)
	}
	after := bus.Commit{SHA: strings.Repeat("a", 40), Parent: shas[0], Message: unsealed}
	if ok, wait := d.sealedLocked(after, dev, ref, d.logSealLocked(dev)); !ok || wait {
		t.Fatal("the look held an unsealed event with signing off")
	}
	if !d.historySealLocked().take(after, dev) {
		t.Fatal("the page refused an unsealed event with signing off")
	}
	on := true
	d.st.TeamOwner = &meshOwner{Policy: bus.RepoPolicy{RequireSigned: &on}}
	ls := d.logSealLocked(dev)
	ls.old = 0 // the recorded tip would otherwise allow this commit
	if ok, wait := d.sealedLocked(after, dev, ref, ls); ok || !wait {
		t.Fatalf("while looking, an unsealed event: taken %v, waits %v; want it to wait", ok, wait)
	}
	h := d.historySealLocked()
	h.old[dev+"\x00"+after.SHA] = true
	if h.take(after, dev) {
		t.Fatal("while looking, the page shows an unsealed event")
	}
	if err := d.lookPage(context.Background(), dev); err != nil {
		t.Fatal(err)
	}
	if got := d.st.SignsLook[dev].Next; got != shas[signsPage] {
		t.Fatalf("after a page the look goes on from %s, want %s", got, shas[signsPage])
	}
	// A restart, from what was saved.
	saved, err := json.Marshal(d.st)
	if err != nil {
		t.Fatal(err)
	}
	var st state
	if err := json.Unmarshal(saved, &st); err != nil {
		t.Fatal(err)
	}
	d = daemonAt(st)
	for d.lookingLocked(dev) {
		if err := d.lookPage(context.Background(), dev); err != nil {
			t.Fatal(err)
		}
	}
	if got := d.st.Signs[dev]; got != shas[len(shas)-1] {
		t.Fatalf("the look kept %q, want the sealed commit %s", got, shas[len(shas)-1])
	}
	ls = d.logSealLocked(dev)
	ls.old = 0
	if ok, wait := d.sealedLocked(after, dev, ref, ls); ok || wait {
		t.Fatalf("once the look is done, an unsealed event after the sealed one: taken %v, waits %v; want it refused", ok, wait)
	}
}

// A log passed over while its device's presence, sealed with the pinned key, says it is on this
// version is taken to seal from the tip passed over to, with no look along it, even after an earlier
// look found nothing sealed; a presence from an older version, or one read before the key was
// pinned, gets a look.
func TestAPresenceThatSealsSparesTheLook(t *testing.T) {
	const dev, tip = "device-0a0a0a0a", "1111111111111111111111111111111111111111"
	for _, c := range []struct {
		name          string
		sealed        bool
		level         int
		passed, looks bool
		looked        bool // a look along the log is done already, and found nothing sealed
	}{
		{"this version", true, teamAdminLevel, true, false, false},
		{"an older version", true, 0, true, true, false},
		{"unsealed", false, teamAdminLevel, true, true, false},
		{"read before the key", true, teamAdminLevel, false, true, false},
		{"looked along before", true, teamAdminLevel, true, false, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := &Daemon{dir: t.TempDir(), log: log.New(io.Discard, "", 0), st: state{Pins: map[string]*keyPin{dev: {Sign: "key"}}},
				peers: map[string]*peer{dev: {sealed: c.sealed, pres: bus.Presence{TeamAdmin: c.level}}}}
			if c.looked {
				d.st.SignsLook = map[string]*signsLook{dev: {Key: "key"}}
			}
			d.learnSignsLocked(dev, tip, c.passed)
			if looks := d.lookingLocked(dev); looks != c.looks || !looks && d.st.Signs[dev] != tip {
				t.Fatalf("looks %v, signs %q; want looks %v", looks, d.st.Signs[dev], c.looks)
			}
		})
	}
}
