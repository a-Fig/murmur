package join

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/a-Fig/murmur/internal/brand"
	"github.com/a-Fig/murmur/internal/client"
	"github.com/a-Fig/murmur/internal/clones"
	"github.com/a-Fig/murmur/internal/here"
	"github.com/a-Fig/murmur/internal/jsonedit"
	"github.com/a-Fig/murmur/internal/proc"
	"github.com/a-Fig/murmur/internal/setup"
	"github.com/a-Fig/murmur/internal/skills"
)

// Uninstall takes Murmur off this machine for this user (#399): what join writes once per user, in
// every agent configuration join registers in, the daemons still running, and the record of this
// machine's clones. A leave can't do that part, since the server entry serves every repo the user
// joined, and a leave can't tell whether its repo is the last. Uninstall can: it reads the record,
// and refuses while a clone on it is still joined, unless leave is set, when it leaves each first.
//
// It never touches a repo's tracked files: the section in AGENTS.md and CLAUDE.md is the team's. Nor
// the binary, which on Windows can't be deleted while it runs: the report says how.
func Uninstall(ctx context.Context, e Env, leave bool) (Report, error) {
	var r Report
	problem := func(what string, err error) { r.Problems = append(r.Problems, what+": "+err.Error()) }
	record, err := clones.DefaultDir()
	if err != nil {
		return r, fmt.Errorf("finding the record of this machine's clones: %w", err)
	}
	if err := recordAway(record); err != nil {
		return r, err
	}
	joined, err := clones.List(record, Joined)
	if err != nil {
		return r, fmt.Errorf("reading the record of this machine's clones (%s): %w", record, err)
	}
	if err := e.refuseOwners(record); err != nil {
		return r, err
	}
	if len(joined) > 0 && !leave {
		var b strings.Builder
		fmt.Fprintf(&b, "%s is still joined in %d %s on this machine:\n", brand.Product, len(joined), plural(len(joined), "clone", "clones"))
		for _, c := range joined {
			fmt.Fprintf(&b, "  - %s (%s)\n", c.Label(), c.Top())
		}
		fmt.Fprintf(&b, "Leave each with `%[1]s join --leave` in it, or run `%[1]s uninstall --leave` to leave them all and uninstall", brand.Command)
		return r, errors.New(b.String())
	}

	// Each clone is left first, so that nothing still joined is left with no server to serve it.
	// A clone whose leave didn't take its consent away stops the uninstall there. done are the
	// clones whose cleanup finished, by ID: only their records are deleted, so that a rerun finds
	// the rest (Sol's reviews of #409). seen has those whose cleanup didn't finish too.
	seen, done := map[string]bool{}, map[string]clones.Clone{}
	for _, c := range joined {
		ok, err := e.leaveClone(ctx, &r, record, c)
		if err != nil {
			return r, err
		}
		if Joined(c.GitDir) {
			return r, fmt.Errorf("%s is still joined in %s, so nothing else was removed; see above", brand.Product, c.Top())
		}
		seen[c.ID()] = true
		if ok {
			done[c.ID()] = c
		}
	}

	// Per user: every agent configuration join registers in.
	byAgent, notes := e.homesWith(true)
	r.Notes = append(r.Notes, notes...)
	for i, a := range agents {
		groups := sameDir(byAgent[i])
		if a.driver == "codex" && len(groups) > 0 {
			// Codex's homes are done together: two may share a hooks.json, whose groups' places the
			// trust in each home's config.toml needs.
			did, notes, err := e.unregisterCodex(ctx, groups)
			r.Did, r.Notes = append(r.Did, did...), append(r.Notes, notes...)
			if err != nil {
				problem(a.label, err)
			}
		}
		for _, hs := range groups {
			if a.driver != "codex" {
				did, notes, err := a.unregister(e, ctx, hs)
				r.Did, r.Notes = append(r.Did, did...), append(r.Notes, notes...)
				if err != nil {
					problem(hs[0].Label, err)
				}
			}
			if dir := skillsDir(a, hs[0]); dir != "" {
				did, notes, err := removeSkills(dir, hs[0].Label)
				r.Did, r.Notes = append(r.Did, did...), append(r.Notes, notes...)
				if err != nil {
					problem(hs[0].Label+" skills", err)
				}
			}
		}
	}

	// The clones that left before, by hand, by an older mur, or in an uninstall that didn't finish:
	// a leave again takes out a hook that stayed and stops a daemon that still runs. A daemon from
	// before 0.3 can't be asked (#389), and the stop says so with its process ID.
	all, err := clones.List(record, func(string) bool { return true })
	if err != nil {
		problem("reading the record of this machine's clones", err)
	}
	for _, c := range all {
		if seen[c.ID()] {
			continue
		}
		ok, err := e.leaveClone(ctx, &r, record, c)
		if err != nil {
			problem("leaving "+c.Top(), err)
		}
		seen[c.ID()] = true
		if ok && err == nil {
			done[c.ID()] = c
		}
	}

	// see is where the report says more about clones that may still be on the record, if any may be.
	// Then nothing says to delete the record, or what it is in, unless they are gone for good: that
	// would hide those that are joined from every later uninstall (#1347).
	see := ""
	rec, err := removeRecord(record, done)
	switch {
	case err != nil:
		see = "Problems above"
		problem("removing the record of this machine's clones ("+record+")", err)
	case rec.kept > 0:
		see = "Not done above"
		r.Notes = append(r.Notes, fmt.Sprintf("Kept %d %s on the record of this machine's clones (%s): ones whose cleanup didn't finish, "+
			"that joined while this ran, or whose folder isn't there now (deleted, or on a drive that isn't mounted). Running uninstall again "+
			"cleans each once it is there; delete that record yourself only if every one of them is gone for good", rec.kept, plural(rec.kept, "clone", "clones"), record))
		if len(rec.links) > 0 {
			// Uninstall never follows or deletes one, and running it again won't help while what it
			// points to is away (#1356).
			r.Notes = append(r.Notes, fmt.Sprintf("%s in %s %s, a link most likely, which uninstall leaves: if the clone %s is gone for good, delete %s yourself, and run uninstall again",
				strings.Join(rec.links, ", "), record, plural(len(rec.links), "isn't an ordinary file", "aren't ordinary files"), plural(len(rec.links), "it records", "they record"), plural(len(rec.links), "it", "them")))
		}
	case len(done) > 0 && rec.gone:
		r.Did = append(r.Did, "Removed the record of this machine's clones ("+record+")")
	case len(done) > 0:
		r.Did = append(r.Did, "Took every clone off the record of this machine's clones ("+record+")")
	}
	if len(rec.removed) > 0 {
		r.Did = append(r.Did, "Removed "+strings.Join(rec.removed, ", ")+" from "+record)
	}
	for _, h := range rec.held {
		r.Notes = append(r.Notes, "Not all removed from "+record+": "+h)
	}

	var left []string
	if rec.link {
		left = append(left, "The folder of the record of this machine's clones ("+record+"), which is a link: uninstall leaves the link and the folder it points to.")
	}
	if len(rec.others) > 0 {
		if slices.ContainsFunc(rec.others, clones.IsCloneFile) { // a folder named like a clone's file
			see = "what the record still holds, above,"
		}
		left = append(left, "The folder of the record of this machine's clones ("+record+"), as it still holds "+strings.Join(rec.others, ", ")+
			", which uninstall doesn't remove.")
	}
	if e.RemoveApp != nil && os.Getenv(clones.DirEnv) == "" && os.Getenv(brand.SessionsDirEnv) == "" {
		left = append(left, e.RemoveApp(&r)...) // not where a test named its own folders, as removeUserFolder
	}
	left = append(left, removeUserFolder(&r, rec, see)...)

	if len(r.Did) == 0 && len(r.Problems) == 0 && len(left) == 0 && len(rec.held) == 0 {
		r.Did = []string{"Nothing to remove: " + brand.Product + " wasn't set up for any agent here"}
	}
	r.Left = append(e.leftovers(), left...)
	switch {
	case rec.first:
		return r, errors.New("not everything was removed; see above for what to do before running it again")
	case len(r.Problems) > 0:
		return r, errors.New("not everything was removed; see above. Running it again retries")
	}
	return r, nil
}

// refuseOwners stops an uninstall while a clone on the record owns its repo's mesh, unless OwnerOK
// says to go ahead (#1287). Uninstalling keeps the clone's keys, but its report says the daemon's
// folder can go, and it takes away the command that would hand ownership on; so it asks first,
// where a leave only warns.
func (e Env) refuseOwners(record string) error {
	if e.OwnerOK || e.OwnsMesh == nil {
		return nil
	}
	owners, err := clones.List(record, e.OwnsMesh)
	if err != nil || len(owners) == 0 {
		return nil // the uninstall reads the record again, and says what is wrong with it
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s on this machine %s the mesh of %s repo:\n", plural(len(owners), "A clone", "Clones"), plural(len(owners), "owns", "own"), plural(len(owners), "its", "their"))
	for _, c := range owners {
		fmt.Fprintf(&b, "  - %s (%s)\n", c.Label(), c.Top())
	}
	fmt.Fprintf(&b, "Ownership is the clone's keys in .git/%s. If the clone or that folder is deleted, %s. "+
		"To hand ownership on first, run `%s owner transfer DEVICE` in the clone, with another device's ID from `%[3]s who`. "+
		"To uninstall anyway and keep ownership where it is, add --owner-ok",
		brand.StateDir, ownerLoss, brand.Command)
	return errors.New(b.String())
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// sameDir groups homes by their configuration: two homes in one directory are one file to edit.
// Codex's can be (a home named by CODEX_HOME that is also the default, see sameCodexKey), and its
// hook's trust is then under both spellings. The directory is compared as the file system sees it,
// so that a link, a junction or a short name to the same home groups with it (Sol's review of #409).
func sameDir(hs []agentHome) [][]agentHome {
	var out [][]agentHome
	for _, h := range hs {
		if h.Dir == "" {
			continue
		}
		i := slices.IndexFunc(out, func(g []agentHome) bool { return sameEntry(g[0].Dir, h.Dir) && sameEntry(g[0].JSON, h.JSON) })
		if i < 0 {
			out = append(out, []agentHome{h})
		} else {
			out[i] = append(out[i], h)
		}
	}
	return out
}

// sameEntry says two paths name one file or directory: the same path, or the same one on disk.
func sameEntry(a, b string) bool {
	if samePath(a, b) {
		return true
	}
	if a == "" || b == "" {
		return false
	}
	x, err := os.Stat(a)
	if err != nil {
		return false
	}
	y, err := os.Stat(b)
	return err == nil && os.SameFile(x, y)
}

// leftovers are what an uninstall leaves for the user, and how to remove each.
func (e Env) leftovers() []string {
	var out []string
	if e.Exe != "" {
		del := "rm '" + strings.ReplaceAll(e.Exe, "'", `'\''`) + "'"
		if runtime.GOOS == "windows" {
			del = "Remove-Item -LiteralPath " + psQuote(e.Exe)
		}
		out = append(out, "The "+brand.Command+" binary, which is running this command and so wasn't deleted: once it has exited, `"+del+"`. "+
			"Its folder ("+filepath.Dir(e.Exe)+") stays on PATH, as other programs may be installed there.")
	}
	return append(out,
		// Not "which nothing reads": a clone uninstall didn't find, or one that joined again while it
		// ran, is still joined, and its folder holds its consent and keys (#1359).
		"In each clone that has left, the daemon's folder (.git/"+brand.StateDir+") and the bus's local refs (refs/"+brand.Name+"/). "+
			"A clone that may still be joined, such as one on a drive that isn't mounted, needs `"+brand.Command+" join --leave` there first. "+
			"Keep the folder in a clone that owns its mesh: its keys are the ownership. "+
			"`git for-each-ref --format='delete %(refname)' refs/"+brand.Name+"/ | git update-ref --no-deref --stdin` removes the refs.",
		"The "+brand.Product+" section in a repo's AGENTS.md and CLAUDE.md, which is the team's: it stays, and asks an agent there whether to join again.",
		"Agent sessions already open keep "+brand.Product+"'s server running until they end, and it does nothing; new ones don't start it.")
}

// leaveClone leaves clone c again, or for the first time, and reports whether that finished: a
// leave takes the clone off the record, and one that didn't finish puts it back. A clone whose
// working tree can't be found from its git directory, one made with --separate-git-dir whose git
// directory isn't .git, is left from its git directory (#749). One whose git directory has gone
// has only its daemon stopped. err is for a clone that can't be put back.
func (e Env) leaveClone(ctx context.Context, r *Report, record string, c clones.Clone) (ok bool, err error) {
	p, lerr := Locate(ctx, c.Top())
	if lerr != nil && filepath.Base(c.GitDir) != ".git" && isDir(c.GitDir) {
		p, lerr = Place{GitDir: c.GitDir}, nil
	}
	if lerr != nil {
		sctx, cancel := context.WithTimeout(ctx, time.Minute)
		stopped, err := client.Stop(sctx, c.GitDir)
		cancel()
		switch {
		case err != nil:
			r.Problems = append(r.Problems, "the daemon of "+c.Top()+": "+err.Error())
			return false, nil
		case stopped:
			r.Did = append(r.Did, "Stopped the daemon of "+c.Top())
		}
		return true, nil
	}
	lr, err := e.leavePlace(ctx, p)
	for _, d := range lr.Did {
		if !strings.HasPrefix(d, "Nothing to undo") {
			r.Did = append(r.Did, c.Label()+": "+d)
		}
	}
	r.Notes = append(r.Notes, lr.Notes...)
	for _, p := range lr.Problems {
		r.Problems = append(r.Problems, c.Label()+": "+p)
	}
	if err != nil && len(lr.Problems) == 0 {
		r.Problems = append(r.Problems, "leaving "+c.Top()+": "+err.Error())
	}
	if len(lr.Problems) == 0 && err == nil {
		return true, nil
	}
	if err := clones.Add(record, c); err != nil {
		return false, fmt.Errorf("%s couldn't be put back on the record of this machine's clones (%s), so running uninstall again won't find it: %w", c.Top(), record, err)
	}
	return false, nil
}

// recordRemoval is what removeRecord did.
type recordRemoval struct {
	kept    int      // how many clones stay on the record
	links   []string // the kept clones' files that aren't ordinary files (links, most likely), by name
	removed []string // the files that went, other than clones', by name
	held    []string // which files the clones shared stay though no clone does, and why
	others  []string // what else is in the folder, by name, when no clone is kept
	link    bool     // the folder is a link, which stays
	gone    bool     // the folder isn't there now
	first   bool     // the error says what to do before another uninstall
}

// errNoTarget is for a record whose folder is a link to one that isn't there now.
var errNoTarget = errors.New("it is a link to a folder that isn't there now, which may hold the record. " +
	"Bring that folder back and run uninstall again, or delete the link if the folder is gone for good")

// recordAway refuses, before anything is changed, a record that may be on a drive that isn't
// mounted: the record's folder, or Murmur's folder it is in, is a link (or a junction) to a folder
// that isn't there now. Read through it, the record looks like none, so uninstall would find no
// joined clone, run without --leave, and clear every agent's setup while clones are joined (#1352).
// Murmur's folder is checked only where the record is its own: one a test or a user named
// (clones.DirEnv) is in some other folder.
func recordAway(record string) error {
	dirs := []string{record}
	if os.Getenv(clones.DirEnv) == "" {
		dirs = []string{filepath.Dir(record), record}
	}
	for _, dir := range dirs {
		if _, err := os.Lstat(dir); err != nil {
			return nil // not there at all: no record, as before
		}
		if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("nothing was removed: the record of this machine's clones (%s) can't be read, as %s %w", record, dir, errNoTarget)
		}
	}
	return nil
}

// errNotFile is why files stay when their lock is a link or a folder, which another uninstall
// leaves too.
var errNotFile = errors.New("isn't an ordinary file, so uninstall leaves it and the files it is the lock of")

// removeFile, readDir and statFile are os.Remove, os.ReadDir and os.Stat. Variables, for the tests.
var (
	removeFile = os.Remove
	readDir    = os.ReadDir
	statFile   = os.Stat
)

// rejoined says whether the clone, which this uninstall left, has joined again. Unlike Joined, it
// says when that can't be told: a clone is off the record only if its consent isn't there.
func rejoined(c clones.Clone) (bool, error) {
	_, err := statFile(Place{GitDir: c.GitDir}.consentPath())
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// removeRecord deletes, from the record of this machine's clones, the files of the clones in done,
// by ID, and any file left half written. If that leaves no clone, it deletes what the clones shared
// there too, and then the folder once it is empty.
func removeRecord(dir string, done map[string]clones.Clone) (r recordRemoval, err error) {
	var entries []os.DirEntry
	for try := 1; ; try++ {
		if entries, err = readDir(dir); err == nil {
			break
		}
		if !errors.Is(err, os.ErrNotExist) {
			return r, err
		}
		fi, lerr := os.Lstat(dir)
		switch {
		case errors.Is(lerr, os.ErrNotExist):
			return recordRemoval{gone: true}, nil
		case lerr != nil:
			return r, lerr
		case !fi.IsDir():
			return recordRemoval{link: true, first: true}, errNoTarget
		case try == 5: // a clone that joins can make the folder between the two looks
			return r, err
		}
	}
	if fi, err := os.Lstat(dir); err == nil {
		r.link = !fi.IsDir()
	}
	remove := func(name string) error {
		err := removeFile(filepath.Join(dir, name))
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err == nil && !clones.IsCloneFile(name) {
			r.removed = append(r.removed, name)
		}
		return err
	}
	var problems []error
	for _, en := range entries {
		name := en.Name()
		if !en.Type().IsRegular() {
			continue
		}
		if strings.HasPrefix(name, ".clone-") {
			if !onRecord(en) {
				if err := remove(name); err != nil {
					return r, errors.Join(append(problems, err)...)
				}
			}
			continue
		}
		id, isJSON := strings.CutSuffix(name, ".json")
		c, ok := done[id]
		if !isJSON || !ok {
			continue
		}
		unsure := func(err error) {
			problems = append(problems, fmt.Errorf("%s may have joined again while this ran, so it stays on the record: %w", c.Top(), err))
		}
		// A clone that joined again since this uninstall left it stays (#1347). The clones are done's,
		// not read from the record again: that can miss one.
		if joined, err := rejoined(c); err != nil {
			unsure(err)
			continue
		} else if joined {
			continue
		}
		if err := remove(name); err != nil {
			return r, errors.Join(append(problems, err)...)
		}
		// A join records consent before it writes the clone's file, so one that wrote it after the
		// look above, and lost it just now, is seen here.
		joined, err := rejoined(c)
		if !joined && err == nil {
			continue
		}
		if aerr := clones.Add(dir, c); aerr != nil {
			what := "joined again"
			if err != nil {
				what = "may have joined again (" + err.Error() + ")"
			}
			r.first = true
			problems = append(problems, fmt.Errorf("%s %s while this ran, and couldn't be put back: %w. Run `%s join --leave` in that clone before running uninstall again, which won't find it",
				c.Top(), what, aerr, brand.Command))
		} else if err != nil {
			unsure(err)
		}
	}
	if len(problems) > 0 {
		return r, errors.Join(problems...) // what the clones share stays for them
	}

	// What stays for a clone, such as a lock its daemon has just made, isn't something that
	// couldn't be removed.
	keep := func(n int) (recordRemoval, error) {
		r.kept, r.held = n, nil
		// For the report only: not readDir, whose listings the tests count.
		entries, _ := os.ReadDir(dir)
		for _, en := range entries {
			if onRecord(en) && !en.Type().IsRegular() && !slices.Contains(r.links, en.Name()) {
				r.links = append(r.links, en.Name())
			}
		}
		return r, nil
	}
	const retry = ". Running uninstall again removes what is left, once it safely can"
	stuck := map[string]bool{} // the sets held says stay, by lock
	for _, s := range sharedByClones {
		kept, err := removeShared(dir, s, remove)
		if kept > 0 {
			return keep(kept)
		}
		if err != nil {
			stuck[s.lock] = true
			why := s.what + ": " + err.Error()
			if !errors.Is(err, errNotFile) {
				why += retry
			}
			r.held = append(r.held, why)
		}
	}
	// Not if it is a link: another uninstall couldn't find what is left where it points. IsDir is
	// false for a junction too.
	if fi, err := os.Lstat(dir); err == nil {
		if r.link = !fi.IsDir(); !r.link {
			os.Remove(dir) // fails, and stays, while something is in it
		}
	}
	for try := 1; ; try++ {
		if entries, err = listRecord(dir); !errors.Is(err, os.ErrNotExist) {
			break
		}
		// Gone, if nothing is there, whichever uninstall removed it. A link to no folder is there. If
		// a folder is, a clone that joins made it since, so it is listed again. One look tells them
		// apart: a folder could be made between two.
		fi, lerr := os.Lstat(dir)
		if errors.Is(lerr, os.ErrNotExist) {
			r.gone, r.link, r.held = true, false, nil
			return r, nil
		}
		if lerr == nil && !fi.IsDir() {
			r.link, r.first, err = true, true, errNoTarget
			break
		}
		if lerr != nil || try == 5 {
			break
		}
	}
	if err != nil {
		return r, err
	}
	if n := cloneCount(entries); n > 0 {
		return keep(n)
	}
	for _, en := range entries {
		name := en.Name()
		i := slices.IndexFunc(sharedByClones, func(s shared) bool { return name == s.lock || s.is(name) })
		switch {
		case i < 0 || !en.Type().IsRegular():
			r.others = append(r.others, name)
		case !stuck[sharedByClones[i].lock]:
			r.held = append(r.held, name+" is still there, or there again"+retry)
		}
	}
	return r, nil
}

// onRecord says a file in the record's folder is a clone's, or one that is being written: deleting
// that would fail the write, and leave a clone that is joining off the record. One dated more than
// a minute from now, either way, was left by a write that didn't finish. One gone since it was
// listed may be in place now, under a name the listing doesn't have.
//
// A link named like a clone's file is on the record too, wherever it points, even nowhere now:
// clones.List follows it, and the clone it records may be on a drive that isn't mounted (#1356). A
// folder isn't.
func onRecord(en os.DirEntry) bool {
	if !strings.HasPrefix(en.Name(), ".clone-") {
		return clones.IsCloneFile(en.Name()) && !en.IsDir()
	}
	if !en.Type().IsRegular() {
		return false
	}
	fi, err := en.Info()
	return err != nil || time.Since(fi.ModTime()).Abs() < time.Minute
}

// listRecord is what either of two listings of the record's folder has. One can miss a file that is
// renamed while it is made, as a clone's is when it is put in place: on btrfs one did in 43 of
// 60,000 tries, and a second had it each time (the review of #1347).
func listRecord(dir string) (all []os.DirEntry, err error) {
	seen := map[string]bool{}
	for range 2 {
		entries, err := readDir(dir)
		if err != nil {
			return nil, err
		}
		for _, en := range entries {
			if !seen[en.Name()] {
				seen[en.Name()] = true
				all = append(all, en)
			}
		}
	}
	return all, nil
}

// cloneCount is how many of entries are on the record. A clone whose file was put in place between
// listRecord's listings can count twice.
func cloneCount(entries []os.DirEntry) (n int) {
	for _, en := range entries {
		if onRecord(en) {
			n++
		}
	}
	return n
}

// countClones is how many clones are on the record now.
func countClones(dir string) (int, error) {
	entries, err := listRecord(dir)
	return cloneCount(entries), err
}

// shared is files the clones share in the record's folder, which go with the last clone, and the
// lock their writers take.
type shared struct {
	what string // for the report
	lock string
	is   func(name string) bool // whether name is one of the files, the lock aside
}

var sharedByClones = []shared{
	// Kept, a clone joined after a new install would take these settings (#816, web/allrepos.go).
	{"the settings for all repos", clones.AllReposFiles[1], func(name string) bool {
		return name == clones.AllReposFiles[0] || strings.HasPrefix(name, clones.AllReposFiles[2])
	}},
	// update/shared.go's (#1177).
	{"the record of update checks", "releases.lock", func(name string) bool {
		return name == "releases.json" || name == "releases.json.tmp"
	}},
}

// sharedWait is how long an uninstall waits for another process to finish with each of those. A
// variable, for the tests.
var sharedWait = 2 * time.Second

// takeLock is proc.Lock. A variable, for the tests.
var takeLock = proc.Lock

// removeShared deletes s's files and their lock (#1347), unless a clone is on the record by then:
// kept says how many are. err is why some stay, which doesn't fail the uninstall, and another takes
// up with whichever are left. Only one lock is held at a time.
//
// The clones are counted and the files deleted while it holds the lock, so no daemon is writing
// them, and the lock's file goes last. A daemon that had that file open can still lock it after
// this lets go, so each writer checks that the file it locked is the one at the path
// (proc.Held.StillAt), as this does in case another uninstall deleted it.
func removeShared(dir string, s shared, remove func(name string) error) (kept int, err error) {
	if kept, err := countClones(dir); err != nil || kept > 0 {
		return kept, err
	}
	path := filepath.Join(dir, s.lock)
	if fi, err := os.Lstat(path); err == nil && !fi.Mode().IsRegular() {
		return 0, fmt.Errorf("%s %w", s.lock, errNotFile)
	}
	// Taking the lock makes its file, so it is taken only if there is something to delete.
	files := func() (names []string, locked bool, err error) {
		entries, err := os.ReadDir(dir)
		for _, en := range entries {
			if en.Type().IsRegular() && s.is(en.Name()) {
				names = append(names, en.Name())
			}
			locked = locked || en.Name() == s.lock
		}
		return names, locked, err
	}
	if names, locked, err := files(); err != nil || len(names) == 0 && !locked {
		return 0, err
	}

	deadline := time.Now().Add(sharedWait)
	var lock *proc.Held
	for {
		lock, err = takeLock(path)
		if err == nil {
			if err = lock.StillAt(path); err == nil {
				break
			}
			lock.Close()
		}
		if !errors.Is(err, proc.ErrLocked) {
			return 0, err
		}
		if !time.Now().Before(deadline) {
			return 0, errors.New("another process is using " + s.lock)
		}
		time.Sleep(20 * time.Millisecond)
	}
	letGo := sync.OnceFunc(func() { lock.Close() })
	defer letGo()

	if kept, err := countClones(dir); err != nil || kept > 0 {
		return kept, err
	}
	names, _, err := files()
	if err != nil {
		return 0, err
	}
	// Windows doesn't delete a file that a process has open the way Go opens it, and daemons read
	// these without the lock.
	retry := func(name string) error {
		for {
			err := remove(name)
			if err == nil || runtime.GOOS != "windows" || !time.Now().Before(deadline) {
				return err
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	for _, name := range names {
		if err := retry(name); err != nil {
			return 0, err
		}
	}
	err = remove(s.lock)
	if err != nil && runtime.GOOS == "windows" {
		// This process's own handle on the lock's file refused that, so another process's would
		// too. Once this one is closed, the file goes only if no daemon has it open, locked or not.
		// That is safe only while Windows refuses to delete a file opened this way, which proc's
		// TestStillAt checks.
		letGo()
		err = retry(s.lock)
	}
	return 0, err
}

// removeUserFolder deletes Murmur's folder in the user's config directory, which holds the record
// of this machine's clones (removeRecord's), the records MCP servers publish of themselves
// (internal/here), and `id`, the random user ID the daily check-ins of 0.2.3 to 0.2.x sent, which
// nothing reads since #199 (#430). The records of servers that have exited go, and the folder with
// them; a server still running keeps its record, since it reads its moves there until its session
// ends, and the folder stays for it. What stays is returned, for the report's "Left for you". A
// folder a test or a user named in place of the default one (clones.DirEnv, brand.SessionsDirEnv)
// is left alone: it may not be Murmur's to delete. rec is what became of the record.
//
// see is empty, or where the report says more about clones that may be recorded in the folder:
// then it doesn't say to delete anything.
func removeUserFolder(r *Report, rec recordRemoval, see string) (left []string) {
	advice := func(del string) string {
		if see != "" {
			return "Clones may still be recorded there: see " + see + " before you delete anything."
		}
		return del
	}
	if os.Getenv(clones.DirEnv) != "" || os.Getenv(brand.SessionsDirEnv) != "" {
		return nil
	}
	config, err := os.UserConfigDir()
	if err != nil {
		return nil
	}
	dir := filepath.Join(config, brand.Name)
	switch fi, err := os.Lstat(dir); {
	case err != nil:
		return nil
	case !fi.IsDir():
		// A link, most likely, which removing would take away and leave what it points to, sessions'
		// records and all. It is the user's to deal with.
		return []string{brand.Product + "'s folder in your config directory (" + dir + "), which is a link or a file rather than a folder, " +
			"so it wasn't touched. " + advice("Delete what it points to once no agent session is using "+brand.Product+".")}
	}
	sessions := filepath.Join(dir, "sessions")
	var live []here.Session
	switch fi, err := os.Lstat(sessions); {
	case err != nil:
	case !fi.IsDir():
		// A link too: removing it would leave what it points to, a running server's record and all.
		return []string{brand.Product + "'s folder in your config directory (" + dir + "), whose sessions (" + sessions + ") is a link or a file " +
			"rather than a folder, so neither was touched. " +
			advice("Delete them, and what they point to, once no agent session is using "+brand.Product+".")}
	default:
		live, err = here.Sessions(sessions) // removes the records of servers that have exited
		if err != nil {
			r.Problems = append(r.Problems, "reading the records of agent sessions ("+sessions+"): "+err.Error())
		}
		os.Remove(sessions)
	}
	id := filepath.Join(dir, "id")
	removedID := false
	if fi, err := os.Lstat(id); err == nil && fi.Mode().IsRegular() {
		if err := os.Remove(id); err != nil {
			r.Problems = append(r.Problems, "removing the old check-ins' user ID ("+id+"): "+err.Error())
		} else {
			removedID = true
		}
	}
	if os.Remove(dir) == nil {
		r.Did = append(r.Did, "Removed "+brand.Product+"'s folder in your config directory ("+dir+")")
		return nil
	}
	if removedID {
		r.Did = append(r.Did, "Removed the user ID that "+brand.Product+"'s old daily check-ins sent ("+id+")")
	}
	entries, _ := os.ReadDir(dir)
	var names []string
	for _, en := range entries {
		names = append(names, en.Name())
	}
	var why []string
	if len(live) > 0 {
		why = append(why, fmt.Sprintf("the records of %d agent %s whose %s server still runs, each removed when its session ends",
			len(live), plural(len(live), "session", "sessions"), brand.Product))
	}
	if rec.kept > 0 && slices.Contains(names, "clones") {
		why = append(why, "the record of the clones kept above")
	}
	if slices.Contains(names, "app") {
		why = append(why, "the desktop app's files, kept above")
	}
	held := strings.Join(names, ", ")
	if len(why) > 0 {
		held += " (" + strings.Join(why, "; ") + ")"
	}
	again := ", or run uninstall again"
	if rec.link || len(rec.others) > 0 {
		again = "" // which would leave those again
	}
	return []string{brand.Product + "'s folder in your config directory (" + dir + "), which still holds " + held +
		". " + advice("Once nothing in it is in use, delete the folder"+again+".")}
}

// readConfig is a user config file's text for an edit, "" for one that isn't there: a regular file
// or a link to one, read where writeAtomic writes, up to jsonedit's cap.
func readConfig(path string) (string, error) {
	b, err := readForEdit(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("%s %w", path, err)
	}
	return string(b), nil
}

// writeJSONConfig writes an edited JSON or JSONC config once it parses: the editors keep every other
// byte, and a slip there would leave a file the agent can't load at all.
func writeJSONConfig(path, text string, perm os.FileMode) error {
	if err := parses(text); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if err := writeAtomic(path, []byte(text), perm); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

// jsonSteps runs edits over text in turn, and reports whether any changed it.
func jsonSteps(text string, steps ...func(string) (string, bool, error)) (string, bool, error) {
	changed := false
	for _, s := range steps {
		var did bool
		var err error
		if text, did, err = s(text); err != nil {
			return "", false, err
		}
		changed = changed || did
	}
	return text, changed, nil
}

func deleteStep(path ...string) func(string) (string, bool, error) {
	return func(t string) (string, bool, error) { return jsonedit.DeleteIn(t, path) }
}

func emptyStep(path ...string) func(string) (string, bool, error) {
	return func(t string) (string, bool, error) { return deleteIfEmpty(t, path) }
}

// unregisterClaudeAt takes Murmur's server out of Claude Code home h, and its allow rule and any
// notice hook of Murmur's out of the settings there. The server goes through `claude mcp remove`
// where the command is there, as join adds it through `claude mcp add`: Claude Code rewrites
// .claude.json while it runs.
func (e Env) unregisterClaudeAt(ctx context.Context, hs []agentHome) (did, notes []string, err error) {
	h := hs[0]
	text, err := readConfig(h.JSON)
	if err != nil {
		return nil, nil, err
	}
	if text != "" {
		if _, found, err := jsonedit.GetIn(text, []string{"mcpServers", brand.MCPServer}); err != nil {
			return nil, nil, fmt.Errorf("%s: %w", h.JSON, err)
		} else if found {
			claude, lerr := e.look("claude")
			if lerr != nil && h.Bin != "" {
				claude, lerr = h.Bin, nil
			}
			if lerr == nil {
				if out, err := e.runClaude(ctx, h, claude, "mcp", "remove", "--scope", "user", brand.MCPServer); err != nil {
					return nil, nil, fmt.Errorf("`claude mcp remove` failed: %v: %s", err, strings.TrimSpace(out))
				}
			} else {
				out, _, err := jsonedit.DeleteIn(text, []string{"mcpServers", brand.MCPServer})
				if err == nil {
					err = writeJSONConfig(h.JSON, out, 0o600)
				}
				if err != nil {
					return nil, nil, err
				}
			}
			did = append(did, h.Label+": removed the "+brand.MCPServer+" MCP server ("+h.JSON+")")
		}
	}

	path := filepath.Join(h.Dir, "settings.json")
	text, err = readConfig(path)
	if err != nil || text == "" {
		return did, nil, err
	}
	out, allowed, err := jsonedit.RemoveIn(text, []string{"permissions", "allow"}, allowRule)
	if err != nil {
		return did, nil, fmt.Errorf("%s: %w", path, err)
	}
	// The notice hook join wrote here (#422).
	hooked := false
	if cfg, perr := jsonedit.Parse([]byte(out)); perr == nil && setup.RemoveHooks(cfg) {
		b, err := jsonedit.Format(cfg, []byte(out))
		if err != nil {
			return did, nil, fmt.Errorf("%s: %w", path, err)
		}
		out, hooked = string(b), true
	}
	if !allowed && !hooked {
		return did, nil, nil
	}
	if err := writeJSONConfig(path, out, 0o644); err != nil {
		return did, nil, err
	}
	if allowed {
		did = append(did, h.Label+": removed the rule that allowed "+brand.Product+"'s tools ("+path+")")
	}
	if hooked {
		did = append(did, h.Label+": removed "+brand.Product+"'s notice hook ("+path+")")
	}
	return did, nil, nil
}

// unregisterCodexAt takes Murmur's server, hook and the hook's trust out of a Codex home.
func (e Env) unregisterCodexAt(ctx context.Context, hs []agentHome) (did, notes []string, err error) {
	return e.unregisterCodex(ctx, [][]agentHome{hs})
}

// codexHooksFile is one hooks.json, read, with Murmur's groups taken out in memory (removeCodexHooks).
type codexHooksFile struct {
	path, text, label string
	out               []byte
	removed           map[string][]int
}

// codexTrustSet is the trust entries one Codex home keys hooks.json under, and the groups taken out
// of that file.
type codexTrustSet struct {
	prefixes []string
	removed  map[string][]int
}

// codexConfig is one config.toml and the homes whose trust it holds.
type codexConfig struct {
	path, label string
	sets        []codexTrustSet
}

// unregisterCodex takes Murmur's server, hook and the hook's trust out of every Codex home in
// groups (each group one directory, sameDir). Codex keys a hook's trust by its group's place in its
// event's list, so taking Murmur's group out moves the user's own groups after it up one, and their
// trust entries are moved with them, as join keeps its group in place for the same reason
// (editCodexHooks). Once hooks.json is written without Murmur's groups, nothing tells a rerun where
// they were, so every edit is made before any is written, a hooks.json or config.toml that two
// homes share (links to a dotfiles repository's) is edited once with what each home needs, and the
// hooks.json files go back as they were if a config.toml can't be written (Sol's reviews of #409).
func (e Env) unregisterCodex(_ context.Context, groups [][]agentHome) (did, notes []string, err error) {
	var files []*codexHooksFile
	var configs []*codexConfig
	for _, hs := range groups {
		path := filepath.Join(hs[0].Dir, "hooks.json")
		var f *codexHooksFile
		if i := slices.IndexFunc(files, func(f *codexHooksFile) bool { return sameEntry(f.path, path) }); i >= 0 {
			f = files[i]
		} else {
			text, out, removed, err := removeCodexHooks(path)
			if err != nil {
				return nil, nil, err
			}
			f = &codexHooksFile{path: path, text: text, label: hs[0].Label, out: out, removed: removed}
			files = append(files, f)
		}
		set := codexTrustSet{removed: f.removed}
		for _, x := range hs {
			if p := codexKeyPath(filepath.Join(x.Dir, "hooks.json"), x.Named) + ":"; !slices.Contains(set.prefixes, p) {
				set.prefixes = append(set.prefixes, p)
			}
		}
		cfg := filepath.Join(hs[0].Dir, "config.toml")
		if i := slices.IndexFunc(configs, func(c *codexConfig) bool { return sameEntry(c.path, cfg) }); i >= 0 {
			configs[i].sets = append(configs[i].sets, set)
		} else {
			configs = append(configs, &codexConfig{path: cfg, label: hs[0].Label, sets: []codexTrustSet{set}})
		}
	}

	server, state := []string{"mcp_servers", brand.MCPServer}, []string{"hooks", "state"}
	type edit struct {
		c         *codexConfig
		text, out string
		gone      [][]string
	}
	var edits []edit
	for _, c := range configs {
		text, err := readConfig(c.path)
		if err != nil {
			return nil, nil, err
		}
		targets := [][]string{server}
		if slices.ContainsFunc(c.sets, func(s codexTrustSet) bool { return len(s.removed) > 0 }) {
			targets = append(targets, []string{"hooks", "state", "*"})
		}
		out, gone, err := editTOMLTables(text, "config.toml", targets, func(p []string) ([]string, bool) {
			if hasPrefix(p, server) {
				return nil, true
			}
			if len(p) != 3 || !hasPrefix(p, state) {
				return nil, false
			}
			for _, s := range c.sets {
				if key, drop := shiftTrust(p[2], s.prefixes, s.removed); drop {
					return nil, true
				} else if key != p[2] {
					return []string{"hooks", "state", key}, false
				}
			}
			return nil, false
		})
		if err == nil && out != text {
			err = checkTOMLEdit(text, out)
		}
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", c.path, err)
		}
		edits = append(edits, edit{c, text, out, gone})
	}

	var written []*codexHooksFile
	restore := func(err error) error {
		for _, f := range written {
			if rerr := writeAtomic(f.path, []byte(f.text), 0o600); rerr != nil {
				return fmt.Errorf("%w; and %s couldn't be put back as it was (%v), so Codex may ask again about your own hooks after %s's", err, f.path, rerr, brand.Product)
			}
		}
		return err
	}
	for _, f := range files {
		if f.out == nil {
			continue
		}
		if err := writeAtomic(f.path, f.out, 0o600); err != nil {
			return nil, nil, restore(fmt.Errorf("%s: %w", f.path, err))
		}
		written = append(written, f)
	}
	for _, ed := range edits {
		if ed.out == ed.text {
			continue
		}
		if err := writeAtomic(ed.c.path, []byte(ed.out), 0o600); err != nil {
			return nil, nil, restore(fmt.Errorf("%s: %w", ed.c.path, err))
		}
	}
	for _, f := range files {
		if f.out != nil {
			did = append(did, f.label+": removed "+brand.Product+"'s hook ("+f.path+")")
		}
	}
	for _, ed := range edits {
		if slices.ContainsFunc(ed.gone, func(p []string) bool { return hasPrefix(p, server) }) {
			did = append(did, ed.c.label+": removed the "+brand.MCPServer+" MCP server ("+ed.c.path+")")
		}
		if slices.ContainsFunc(ed.gone, func(p []string) bool { return hasPrefix(p, state) }) {
			did = append(did, ed.c.label+": removed the trust of "+brand.Product+"'s hook ("+ed.c.path+")")
		}
	}
	return did, nil, nil
}

// removeCodexHooks reads the hooks.json at path. It returns the file's text, and the text without
// every group of Murmur's (isMurmurGroup), an event left with none taken out too; out is nil where
// it has none. removed are the places the groups had, by event as Codex names it in trust keys
// (post_tool_use). It writes nothing.
func removeCodexHooks(path string) (text string, out []byte, removed map[string][]int, err error) {
	text, err = readConfig(path)
	if err != nil || text == "" {
		return text, nil, nil, err
	}
	doc, err := jsonedit.Parse([]byte(text))
	if err != nil {
		return "", nil, nil, fmt.Errorf("%s isn't a JSON object (%v), so it was left alone", path, err)
	}
	hooks := doc.Object("hooks")
	removed = map[string][]int{}
	for _, ev := range hooks.Keys() {
		v, _ := hooks.Get(ev)
		groups, ok := v.([]any)
		if !ok {
			continue
		}
		var kept []any
		for i, g := range groups {
			if isMurmurGroup(g) {
				removed[snakeCase(ev)] = append(removed[snakeCase(ev)], i)
			} else {
				kept = append(kept, g)
			}
		}
		switch {
		case len(kept) == len(groups):
		case len(kept) == 0:
			hooks.Delete(ev)
		default:
			hooks.Set(ev, kept)
		}
	}
	if len(removed) == 0 {
		return text, nil, nil, nil
	}
	out, err = jsonedit.Format(doc, []byte(text))
	if err != nil {
		return "", nil, nil, fmt.Errorf("%s: %w", path, err)
	}
	return text, out, removed, nil
}

// snakeCase is an event's name as Codex writes it in a trust key: PostToolUse is post_tool_use.
func snakeCase(s string) string {
	var b strings.Builder
	for i, r := range s {
		if unicode.IsUpper(r) {
			if i > 0 {
				b.WriteByte('_')
			}
			r = unicode.ToLower(r)
		}
		b.WriteRune(r)
	}
	return b.String()
}

// shiftTrust is what becomes of the trust entry keyed key once the groups removed are out of
// hooks.json: drop for one of theirs, and the key with its group's new place for a later group of
// the same event. A key under none of prefixes (another file's hooks) stays as it is.
func shiftTrust(key string, prefixes []string, removed map[string][]int) (string, bool) {
	for _, p := range prefixes {
		rest, ok := strings.CutPrefix(key, p)
		if !ok {
			continue
		}
		parts := strings.Split(rest, ":")
		if len(parts) != 3 {
			return key, false
		}
		at, err := strconv.Atoi(parts[1])
		gone := removed[parts[0]]
		if err != nil || len(gone) == 0 {
			return key, false
		}
		if slices.Contains(gone, at) {
			return "", true
		}
		before := 0
		for _, g := range gone {
			if g < at {
				before++
			}
		}
		parts[1] = strconv.Itoa(at - before)
		return p + strings.Join(parts, ":"), false
	}
	return key, false
}

// editTOMLTables returns text with each table header passed to act, which says what becomes of the
// table: drop takes it out, its header and its lines, with the blank line before it; a non-nil
// rename gives the header that path. act sees the headers of subtables too ([mcp_servers.murmur.env]),
// and must have no effects: it is also asked about keys. Every other byte stays. dropped are the
// headers of the tables taken out.
//
// targets are the tables act may change, "*" in one standing for any key: a key that sets one act
// would change from outside its own table (a dotted key, or an inline table that holds it) is
// refused, as join refuses it, since this edit would miss it.
func editTOMLTables(text, file string, targets [][]string, act func(path []string) (rename []string, drop bool)) (out string, dropped [][]string, err error) {
	lines := strings.Split(text, "\n")
	type header struct {
		at   int
		drop bool
	}
	var headers []header
	open := ""
	var table []string
	dropping, renamed := false, false
	inStr := make([]bool, len(lines)) // the line starts inside a multi-line string
	for i, raw := range lines {
		line := strings.TrimRight(raw, "\r")
		inString := open != ""
		inStr[i] = inString
		if open = tomlLineEnd(line, open); inString {
			continue
		}
		if path, ok := tableHeader(line); ok {
			table = path
			rename, d := act(path)
			dropping = d
			headers = append(headers, header{i, d})
			if d {
				dropped = append(dropped, path)
			} else if rename != nil {
				name := make([]string, len(rename))
				for j, k := range rename {
					name[j] = tomlBareKey(k)
				}
				lb, rb := "[", "]"
				if strings.HasPrefix(strings.TrimSpace(line), "[[") {
					lb, rb = "[[", "]]"
				}
				lines[i] = lb + strings.Join(name, ".") + rb + raw[len(line):]
				renamed = true
			}
			continue
		}
		if dropping {
			continue
		}
		key, _, ok := keyValue(line)
		if !ok {
			continue
		}
		full := append(append([]string(nil), table...), key...)
		for _, t := range targets {
			touched := false
			if len(full) >= len(t) && matchesPrefix(full, t) && !matchesPrefix(table, t) {
				rename, d := act(full[:len(t)])
				touched = d || rename != nil
			}
			if touched || prefixOf(full, t) {
				return "", nil, fmt.Errorf("%s sets %s in a form uninstall doesn't edit (a dotted key or an inline table): take %s's entries out of it by hand", file, strings.Join(full, "."), brand.Product)
			}
		}
	}
	if len(dropped) == 0 && !renamed {
		return text, nil, nil
	}
	// A dropped table goes from its header to its last line with a key or value on it, and the blank
	// line before it goes too, so the tables around it keep one blank line between them. One with
	// nothing kept before it takes its trailing blank lines instead. A comment after its last key is
	// the user's, about what follows, as join writes none: it stays (#740). A line of a multi-line
	// string is the value's, whatever it starts with. The empty string after the last newline is the
	// file's end, not a line, and stays.
	drop := make([]bool, len(lines))
	for n, h := range headers {
		if !h.drop {
			continue
		}
		next := len(lines)
		if n+1 < len(headers) {
			next = headers[n+1].at
		}
		last := h.at
		for i := h.at; i < next; i++ {
			if t := strings.TrimSpace(lines[i]); t != "" && (inStr[i] || !strings.HasPrefix(t, "#")) {
				last = i
			}
		}
		for i := h.at; i <= last; i++ {
			drop[i] = true
		}
		keptBefore := false
		for i := 0; i < h.at; i++ {
			if !drop[i] && strings.TrimSpace(lines[i]) != "" {
				keptBefore = true
				break
			}
		}
		switch {
		case !keptBefore:
			for i := last + 1; i < next && i < len(lines)-1 && strings.TrimSpace(lines[i]) == ""; i++ {
				drop[i] = true
			}
			for i := 0; i < h.at; i++ {
				drop[i] = true // blank lines only
			}
		case h.at > 0 && strings.TrimSpace(lines[h.at-1]) == "":
			drop[h.at-1] = true
		}
	}
	var kept []string
	for i, l := range lines {
		if !drop[i] {
			kept = append(kept, l)
		}
	}
	// A file that ended in a dropped table with no newline after it ends in the last kept line, whose
	// CRLF went with what followed it: its \r alone would be a lone CR, which TOML forbids (#783).
	if n := len(kept); n > 0 && drop[len(lines)-1] {
		kept[n-1] = strings.TrimSuffix(kept[n-1], "\r")
	}
	return strings.Join(kept, "\n"), dropped, nil
}

// tomlBareKey writes a key bare where TOML allows it, else quoted (tomlKey).
func tomlBareKey(k string) string {
	if k != "" && strings.Trim(k, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-") == "" {
		return k
	}
	return tomlKey(k)
}

// matchesPrefix says path starts with pattern, "*" in pattern matching any key.
func matchesPrefix(path, pattern []string) bool {
	if len(path) < len(pattern) {
		return false
	}
	for i, p := range pattern {
		if p != "*" && p != path[i] {
			return false
		}
	}
	return true
}

// prefixOf says path is a strict prefix of pattern: a key there sets the whole of what pattern names.
func prefixOf(path, pattern []string) bool {
	return len(path) < len(pattern) && matchesPrefix(pattern[:len(path)], path)
}

// unregisterGrokAt takes Murmur's server, its allow rule and its hook file out of a Grok home.
func (e Env) unregisterGrokAt(_ context.Context, hs []agentHome) (did, notes []string, err error) {
	h := hs[0]
	path := filepath.Join(h.Dir, "config.toml")
	text, err := readConfig(path)
	if err != nil {
		return nil, nil, err
	}
	if text != "" {
		server := []string{"mcp_servers", brand.MCPServer}
		out, gone, err := editTOMLTables(text, "config.toml", [][]string{server}, func(p []string) ([]string, bool) {
			return nil, hasPrefix(p, server)
		})
		dropped := len(gone) > 0
		var allowed bool
		if err == nil {
			out, allowed, err = removeTOMLListItem(out, "permission", "allow", grokAllow, "config.toml")
		}
		if err == nil && out != text {
			err = checkTOMLEdit(text, out)
		}
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", path, err)
		}
		if out != text {
			if err := writeAtomic(path, []byte(out), 0o600); err != nil {
				return nil, nil, fmt.Errorf("%s: %w", path, err)
			}
		}
		if dropped {
			did = append(did, h.Label+": removed the "+brand.MCPServer+" MCP server ("+path+")")
		}
		if allowed {
			did = append(did, h.Label+": removed the rule that allowed "+brand.Product+"'s tools ("+path+")")
		}
	}
	hook := filepath.Join(h.Dir, "hooks", grokHookFile)
	gone, note, err := removeOwned(hook, func(b []byte) bool { return bytes.Contains(b, []byte(" hook grok")) })
	if gone {
		did = append(did, h.Label+": removed "+brand.Product+"'s hook ("+hook+")")
	}
	if note != "" {
		notes = append(notes, h.Label+": "+note)
	}
	return did, notes, err
}

// removeTOMLListItem is addTOMLListItem's undoing: text without item in the list key of [table].
// changed is false, and out is text, when it isn't there. A list in a form join doesn't edit is
// left, and is an error only if it holds item.
func removeTOMLListItem(text, table, key, item, file string) (out string, changed bool, err error) {
	lines := strings.Split(text, "\n")
	open := ""
	var current []string
	for i, raw := range lines {
		line := strings.TrimRight(raw, "\r")
		inString := open != ""
		if open = tomlLineEnd(line, open); inString {
			continue
		}
		if path, ok := tableHeader(line); ok {
			current = path
			continue
		}
		path, val, ok := keyValue(line)
		if !ok || !slicesEqual(current, []string{table}) || len(path) != 1 || path[0] != key {
			continue
		}
		items, after, ok := stringListRest(val)
		if !ok || (after != "" && after[0] != '#') {
			if strings.Contains(val, item) {
				return "", false, fmt.Errorf("%s has %s in [%s] in a form uninstall doesn't edit: take %q out of it by hand", file, key, table, item)
			}
			return text, false, nil
		}
		if !slices.Contains(items, item) {
			return text, false, nil
		}
		items = slices.DeleteFunc(items, func(s string) bool { return s == item })
		if after != "" {
			after = " " + after
		}
		lines[i] = key + " = [" + joinQuoted(items) + "]" + after + raw[len(line):]
		return strings.Join(lines, "\n"), true, nil
	}
	return text, false, nil
}

// removeOwned deletes the file at path if ours says it is one Murmur wrote. A file that isn't, or
// that is a link (the link is the user's), is left, with a note saying so.
func removeOwned(path string, ours func([]byte) bool) (removed bool, note string, err error) {
	fi, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, "", nil
	}
	if err != nil {
		return false, "", err
	}
	if !fi.Mode().IsRegular() {
		return false, "left " + path + " alone: it isn't a regular file (a link, say), so it may be someone else's; delete it if it is " + brand.Product + "'s", nil
	}
	b, err := jsonedit.ReadText(path)
	if err != nil {
		return false, "", fmt.Errorf("%s %w", path, err)
	}
	if !ours(b) {
		return false, "left " + path + " alone: it isn't the one " + brand.Product + " writes", nil
	}
	if err := os.Remove(path); err != nil {
		return false, "", err
	}
	return true, "", nil
}

// unregisterOpenCodeAt takes Murmur's entries, of either shape, out of both of OpenCode's files.
func (e Env) unregisterOpenCodeAt(_ context.Context, hs []agentHome) (did, notes []string, err error) {
	h := hs[0]
	for _, name := range []string{"opencode.json", "opencode.jsonc"} {
		path := filepath.Join(h.Dir, name)
		text, err := readConfig(path)
		if err != nil {
			return did, notes, err
		}
		if text == "" {
			continue
		}
		out, server, err := jsonSteps(text,
			deleteStep(openCodeV2.server...), emptyStep("mcp", "servers"),
			deleteStep(openCodeV1.server...), emptyStep("mcp"))
		if err != nil {
			return did, notes, fmt.Errorf("%s: %w", path, err)
		}
		out, rule, err := jsonSteps(out,
			func(t string) (string, bool, error) {
				return jsonedit.RemoveIn(t, []string{"permissions"}, openCodeV2Rule)
			},
			emptyStep("permissions"),
			deleteStep(openCodeV1Rule...), emptyStep("permission"))
		if err != nil {
			return did, notes, fmt.Errorf("%s: %w", path, err)
		}
		if out == text {
			continue
		}
		if err := writeJSONConfig(path, out, 0o644); err != nil {
			return did, notes, err
		}
		if server {
			did = append(did, h.Label+": removed the "+brand.MCPServer+" MCP server ("+path+")")
		}
		if rule {
			did = append(did, h.Label+": removed the rule that allowed "+brand.Product+"'s tools ("+path+")")
		}
	}
	gone, note, err := removeOpenCodePlugin(h.Dir)
	if gone {
		did = append(did, h.Label+": removed "+brand.Product+"'s plugin, its hook there ("+openCodePluginPath(h.Dir)+")")
	}
	if note != "" {
		notes = append(notes, h.Label+": "+note)
	}
	return did, notes, err
}

// unregisterMuseAt takes Murmur's server out of Muse's settings.json.
func (e Env) unregisterMuseAt(_ context.Context, hs []agentHome) (did, notes []string, err error) {
	path := filepath.Join(hs[0].Dir, "settings.json")
	text, err := readConfig(path)
	if err != nil || text == "" {
		return nil, nil, err
	}
	out, changed, err := jsonSteps(text, deleteStep("mcpServers", brand.MCPServer), emptyStep("mcpServers"))
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", path, err)
	}
	if !changed {
		return nil, nil, nil
	}
	if err := writeJSONConfig(path, out, 0o644); err != nil {
		return nil, nil, err
	}
	return []string{hs[0].Label + ": removed the " + brand.MCPServer + " MCP server (" + path + ")"}, nil, nil
}

// unregisterPiAt deletes Murmur's Pi extension, which is both its server and its hook there.
func (e Env) unregisterPiAt(_ context.Context, hs []agentHome) (did, notes []string, err error) {
	path := piExtensionPath(hs[0].Dir)
	gone, note, err := removeOwned(path, func(b []byte) bool { return bytes.HasPrefix(b, []byte(piMarker)) })
	if gone {
		did = append(did, hs[0].Label+": removed "+brand.Product+"'s extension, its MCP server and hook there ("+path+")")
	}
	if note != "" {
		notes = append(notes, hs[0].Label+": "+note)
	}
	return did, notes, err
}

// removeSkills deletes Murmur's skills from an agent's skills folder: each SKILL.md with the
// skills' marker, and its folder once that is empty. One without the marker is a user's own.
func removeSkills(dir, label string) (did, notes []string, err error) {
	var gone []string
	for _, s := range skills.All() {
		path := filepath.Join(dir, s.Name, "SKILL.md")
		removed, note, err := removeOwned(path, func(b []byte) bool { return bytes.Contains(b, []byte(skills.Marker)) })
		if note != "" {
			notes = append(notes, label+": "+note)
		}
		if err != nil {
			return did, notes, err
		}
		if removed {
			os.Remove(filepath.Dir(path)) // stays if anything else is in it
			gone = append(gone, s.Name)
		}
	}
	if len(gone) > 0 {
		did = append(did, label+": removed the "+strings.Join(gone, " and ")+" skills ("+dir+")")
	}
	return did, notes, nil
}
