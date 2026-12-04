package daemon_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/a-Fig/murmur/internal/daemon"
	"github.com/a-Fig/murmur/internal/proto"
)

// The send path limit's harder cases (#773): a folder swapped for a link between two looks, a main
// worktree whose git directory is elsewhere, a worktree inside the main one, and on Windows a
// junction and a temp folder under its short name.

const refusedSend = "isn't in this repo's clone or the temp folder"

func sendOne(d *device, sess, path string) string {
	return d.do(proto.Request{Op: proto.OpSend, Session: sess, To: "*", Subject: "a file", Files: []string{path}}).Error
}

func putFile(t *testing.T, path string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("contents of "+filepath.Base(path)), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// A folder in the main worktree swapped for a link to the git directory after it was looked at,
// and before it is opened, leads nowhere: the folder opened isn't the one looked at. Not parallel:
// the hook is the package's.
func TestSendRefusesAFolderSwappedForALinkToTheGitDirectory(t *testing.T) {
	remote := newRemote(t)
	a := newDeviceWith(t, remote, func(d *device) { d.tempDir = t.TempDir() })
	a.session("aaaaaa", "")
	clone := filepath.Dir(a.gitDir)
	// sub/config, a file of the same name as the git directory's, which the swap would read.
	path := putFile(t, filepath.Join(clone, "sub", "config"))
	if err := sendOne(a, "aaaaaa", path); err != "" {
		t.Fatalf("before the swap: %s", err)
	}
	// A link a user can make: a junction on Windows, which needs no privilege; a symbolic link
	// elsewhere.
	link := func(at string) error {
		if runtime.GOOS == "windows" {
			if out, err := exec.Command("cmd", "/c", "mklink", "/J", at, a.gitDir).CombinedOutput(); err != nil {
				return fmt.Errorf("%v: %s", err, out)
			}
			return nil
		}
		return os.Symlink(".git", at)
	}
	if err := link(filepath.Join(clone, "probe")); err != nil {
		t.Skipf("can't make a link here: %v", err)
	}
	os.Remove(filepath.Join(clone, "probe"))
	swapped := false
	t.Cleanup(daemon.SetSendRace(func(part string) {
		if part != "sub" || swapped {
			return
		}
		swapped = true
		if err := os.Rename(filepath.Join(clone, "sub"), filepath.Join(clone, "sub-was")); err != nil {
			t.Error(err)
		}
		if err := link(filepath.Join(clone, "sub")); err != nil {
			t.Error(err)
		}
	}))
	// Refused, whether the opening follows the link and finds another folder than the one looked at
	// or won't follow it at all.
	if err := sendOne(a, "aaaaaa", path); err == "" {
		t.Error("with sub swapped for a link to .git, the file was sent")
	} else {
		t.Logf("refused: %s", err)
	}
	if !swapped {
		t.Error("the swap never ran")
	}
}

// A main worktree made with --separate-git-dir is found from a session's folder, followed through
// its links; the git directory, though it is no worktree's .git folder, is still refused. A
// worktree inside the main one is a worktree too.
func TestSendReadsAMainWorktreeWithItsGitDirectoryElsewhere(t *testing.T) {
	t.Parallel()
	remote := newRemote(t)
	base := t.TempDir()
	main, sep, temp := filepath.Join(base, "main"), filepath.Join(base, "sep.git"), filepath.Join(base, "temp")
	if err := os.MkdirAll(temp, 0o700); err != nil {
		t.Fatal(err)
	}
	git(t, base, "clone", "-q", "--no-local", "--separate-git-dir", sep, remote, main)
	a := newDeviceWith(t, remote, func(d *device) { d.gitDir, d.tempDir = sep, temp })
	file := putFile(t, filepath.Join(main, "docs", "notes.txt"))
	a.session("bbbbbb", "") // in no folder
	if err := sendOne(a, "bbbbbb", file); !strings.Contains(err, refusedSend) {
		t.Errorf("with no session in the main worktree, which is then found nowhere: %q, want it refused", err)
	}
	// A worktree inside the main one is one of its own, by its registration: it is sent from while
	// the main worktree around it, which no session holds yet, isn't one (Sol's review of #807).
	nested := filepath.Join(main, "nested")
	git(t, main, "worktree", "add", "-q", "--detach", nested)
	if err := sendOne(a, "bbbbbb", putFile(t, filepath.Join(nested, "diff.txt"))); err != "" {
		t.Errorf("a file in a worktree inside the main one: %s", err)
	}
	// The session's folder, reached by a link: a junction on Windows, which needs no privilege.
	link := filepath.Join(base, "into-main")
	if runtime.GOOS == "windows" {
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, main).CombinedOutput(); err != nil {
			t.Fatalf("mklink /J: %v\n%s", err, out)
		}
	} else if err := os.Symlink(main, link); err != nil {
		t.Fatal(err)
	}
	conn, _, err := a.c.Hello(context.Background(), proto.Hello{ID: "aaaaaa", Agent: "test", Cwd: filepath.Join(link, "docs")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	if err := sendOne(a, "aaaaaa", file); err != "" {
		t.Errorf("a file in a main worktree whose git directory is elsewhere, its session's folder by a link: %s", err)
	}
	if err := sendOne(a, "aaaaaa", filepath.Join(sep, "config")); !strings.Contains(err, refusedSend) {
		t.Errorf("the separate git directory's config: %q, want it refused", err)
	}
}

// A junction, which any Windows user can make, is followed as a link is: into the clone it is
// sent from, and into the git directory or elsewhere it is refused.
func TestSendFollowsAJunctionAsALink(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("junctions are Windows'")
	}
	t.Parallel()
	remote := newRemote(t)
	base := t.TempDir()
	temp, outside := filepath.Join(base, "temp"), filepath.Join(base, "outside")
	a := newDeviceWith(t, remote, func(d *device) { d.tempDir = temp })
	a.session("aaaaaa", "")
	clone := filepath.Dir(a.gitDir)
	putFile(t, filepath.Join(clone, "src", "main.go"))
	secret := putFile(t, filepath.Join(outside, "id_ed25519"))
	junction := func(link, target string) string {
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
			t.Fatalf("mklink /J %s %s: %v\n%s", link, target, err, out)
		}
		return link
	}
	if err := os.MkdirAll(temp, 0o700); err != nil {
		t.Fatal(err)
	}
	src := junction(filepath.Join(temp, "src"), filepath.Join(clone, "src"))
	if err := sendOne(a, "aaaaaa", filepath.Join(src, "main.go")); err != "" {
		t.Errorf("by a junction into the clone: %s", err)
	}
	for what, path := range map[string]string{
		"by a junction to the git directory":  filepath.Join(junction(filepath.Join(temp, "g"), a.gitDir), "config"),
		"by a junction to a folder elsewhere": filepath.Join(junction(filepath.Join(temp, "out"), outside), filepath.Base(secret)),
	} {
		if err := sendOne(a, "aaaaaa", path); !strings.Contains(err, refusedSend) {
			t.Errorf("%s: %q, want it refused", what, err)
		}
	}
}

// A temp folder named by its short Windows name (RUNNER~1, as GitHub's runners have it) takes a file
// by its long name, and the other way round.
func TestSendTakesTempByItsShortName(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("short names are Windows'")
	}
	t.Parallel()
	long := filepath.Join(t.TempDir(), "a temp folder with a long name")
	shot := putFile(t, filepath.Join(long, "shot.png"))
	short := shortName(long)
	if short == "" || strings.EqualFold(short, long) {
		t.Skipf("no short name here: %q", short)
	}
	remote := newRemote(t)
	for what, c := range map[string]struct{ temp, file string }{
		"temp by its short name, the file by its long": {short, shot},
		"temp by its long name, the file by its short": {long, filepath.Join(short, "shot.png")},
	} {
		a := newDeviceWith(t, remote, func(d *device) { d.tempDir = c.temp })
		a.session("aaaaaa", "")
		if err := sendOne(a, "aaaaaa", c.file); err != "" {
			t.Errorf("%s: %s", what, err)
		}
	}
}

func TestSendRefusesAnyGitFolder(t *testing.T) {
	t.Parallel()
	remote := newRemote(t)
	temp := t.TempDir()
	a := newDeviceWith(t, remote, func(d *device) { d.tempDir = temp })
	a.session("aaaaaa", "")
	clone := filepath.Dir(a.gitDir)

	nested := filepath.Join(clone, "nested")
	if err := os.MkdirAll(nested, 0o700); err != nil {
		t.Fatal(err)
	}
	git(t, nested, "init", "-q")
	nestedConfig := filepath.Join(nested, ".git", "config")
	nestedOrdinary := putFile(t, filepath.Join(nested, "notes.txt"))

	tempGit := putFile(t, filepath.Join(temp, ".Git", "config"))
	tempUpperGit := putFile(t, filepath.Join(temp, "other", ".GIT", "config"))

	bare := filepath.Join(temp, "bare.git")
	git(t, temp, "init", "-q", "--bare", bare)
	bareConfig := filepath.Join(bare, "config")

	// A git directory under a non-.git name (such as a Windows 8.3 alias like GIT~1 or a separate
	// git dir) is still refused by its git directory contents (HEAD + objects/ or commondir).
	aliasDir := filepath.Join(temp, "GIT~1")
	putFile(t, filepath.Join(aliasDir, "HEAD"))
	if err := os.MkdirAll(filepath.Join(aliasDir, "objects"), 0o700); err != nil {
		t.Fatal(err)
	}
	aliasConfig := putFile(t, filepath.Join(aliasDir, "config"))

	wtDir := filepath.Join(temp, "wtmeta")
	putFile(t, filepath.Join(wtDir, "HEAD"))
	putFile(t, filepath.Join(wtDir, "commondir"))
	wtConfig := putFile(t, filepath.Join(wtDir, "config"))

	// Ordinary files, including directories with only HEAD or only objects/, still send.
	tempOrdinary := putFile(t, filepath.Join(temp, "plain.txt"))
	putFile(t, filepath.Join(temp, "only-head", "HEAD"))
	onlyHeadFile := putFile(t, filepath.Join(temp, "only-head", "notes.txt"))
	if err := os.MkdirAll(filepath.Join(temp, "only-objects", "objects"), 0o700); err != nil {
		t.Fatal(err)
	}
	onlyObjectsFile := putFile(t, filepath.Join(temp, "only-objects", "notes.txt"))

	refused := map[string]string{
		"nested repo .git/config":          nestedConfig,
		"temp .Git/config":                 tempGit,
		"temp other/.GIT/config":           tempUpperGit,
		"bare repo config":                 bareConfig,
		"aliased git dir config":           aliasConfig,
		"worktree git dir (commondir) cfg": wtConfig,
	}
	for what, path := range refused {
		if err := sendOne(a, "aaaaaa", path); !strings.Contains(err, refusedSend) {
			t.Errorf("%s: %q, want it refused", what, err)
		}
	}
	for what, path := range map[string]string{
		"ordinary file in nested repo": nestedOrdinary,
		"ordinary file in temp":        tempOrdinary,
		"folder with only HEAD":        onlyHeadFile,
		"folder with only objects/":    onlyObjectsFile,
	} {
		if err := sendOne(a, "aaaaaa", path); err != "" {
			t.Errorf("%s: %s", what, err)
		}
	}
	if runtime.GOOS != "windows" {
		// On Unix, backslash is a legal filename character, so build\.git is not a .git component.
		backslashFile := putFile(t, filepath.Join(temp, `build\.git`))
		if err := sendOne(a, "aaaaaa", backslashFile); err != "" {
			t.Errorf("unix filename containing backslash before .git: %s", err)
		}
		backslashDirFile := putFile(t, filepath.Join(temp, `dir\.git`, "notes.txt"))
		if err := sendOne(a, "aaaaaa", backslashDirFile); err != "" {
			t.Errorf("unix dir containing backslash before .git: %s", err)
		}
	}

	// Send roots placed inside a .git folder or a bare git directory are refused too.
	for what, rootDir := range map[string]string{
		"temp root inside nested .git": filepath.Join(nested, ".git", "hooks"),
		"temp root inside bare repo":   filepath.Join(bare, "hooks"),
	} {
		inside := putFile(t, filepath.Join(rootDir, "sample.txt"))
		b := newDeviceWith(t, remote, func(d *device) { d.tempDir = rootDir })
		b.session("bbbbbb", "")
		if err := sendOne(b, "bbbbbb", inside); !strings.Contains(err, refusedSend) {
			t.Errorf("%s: %q, want it refused", what, err)
		}
	}
}

func TestSendRefusesSymlinkHeadGitDir(t *testing.T) {
	t.Parallel()
	remote := newRemote(t)
	temp := t.TempDir()
	symlinkGit := filepath.Join(temp, "legacy-git-dir")
	if err := os.MkdirAll(filepath.Join(symlinkGit, "objects"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("refs/heads/main", filepath.Join(symlinkGit, "HEAD")); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlinks require privileges on Windows: %v", err)
		}
		t.Fatal(err)
	}
	cfg := putFile(t, filepath.Join(symlinkGit, "config"))
	a := newDeviceWith(t, remote, func(d *device) { d.tempDir = temp })
	a.session("aaaaaa", "")
	if err := sendOne(a, "aaaaaa", cfg); !strings.Contains(err, refusedSend) {
		t.Errorf("git dir with symlink HEAD -> refs/heads/main: %q, want it refused", err)
	}
	// Also refused when a send root sits inside it.
	hooks := filepath.Join(symlinkGit, "hooks")
	inside := putFile(t, filepath.Join(hooks, "sample.txt"))
	b := newDeviceWith(t, remote, func(d *device) { d.tempDir = hooks })
	b.session("bbbbbb", "")
	if err := sendOne(b, "bbbbbb", inside); !strings.Contains(err, refusedSend) {
		t.Errorf("temp root inside symlink-HEAD git dir: %q, want it refused", err)
	}
}

func TestSendRefusesGitDirWithSymlinkedObjects(t *testing.T) {
	t.Parallel()
	temp := t.TempDir()
	bare := filepath.Join(temp, "bare.git")
	git(t, temp, "init", "--bare", bare)
	objects := filepath.Join(bare, "objects")
	target := filepath.Join(t.TempDir(), "objects")
	if err := os.Rename(objects, target); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, objects); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlinks require privileges on Windows: %v", err)
		}
		t.Fatal(err)
	}

	remote := newRemote(t)
	a := newDeviceWith(t, remote, func(d *device) { d.tempDir = temp })
	a.session("aaaaaa", "")
	if err := sendOne(a, "aaaaaa", filepath.Join(bare, "config")); !strings.Contains(err, refusedSend) {
		t.Errorf("git dir with symlinked objects: %q, want it refused", err)
	}

	hooks := filepath.Join(bare, "hooks")
	inside := putFile(t, filepath.Join(hooks, "sample.txt"))
	b := newDeviceWith(t, remote, func(d *device) { d.tempDir = hooks })
	b.session("bbbbbb", "")
	if err := sendOne(b, "bbbbbb", inside); !strings.Contains(err, refusedSend) {
		t.Errorf("temp root inside git dir with symlinked objects: %q, want it refused", err)
	}
}

func TestSendRefusesGitFolderByShortName(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("short names are Windows'")
	}
	t.Parallel()
	remote := newRemote(t)
	temp := t.TempDir()
	a := newDeviceWith(t, remote, func(d *device) { d.tempDir = temp })
	a.session("aaaaaa", "")
	clone := filepath.Dir(a.gitDir)

	nested := filepath.Join(clone, "nested")
	if err := os.MkdirAll(nested, 0o700); err != nil {
		t.Fatal(err)
	}
	git(t, nested, "init", "-q")
	nestedGit := filepath.Join(nested, ".git")
	tempGit := filepath.Join(temp, ".Git")
	putFile(t, filepath.Join(tempGit, "config"))
	tempGitSub := filepath.Join(tempGit, "sub")
	putFile(t, filepath.Join(tempGitSub, "sample.txt"))

	shortNested := shortName(nestedGit)
	shortTemp := shortName(tempGit)
	nestedAliased := shortNested != "" && !strings.EqualFold(filepath.Base(shortNested), ".git")
	tempAliased := shortTemp != "" && !strings.EqualFold(filepath.Base(shortTemp), ".git")
	if !nestedAliased && !tempAliased {
		t.Skipf("8.3 short names for .git are not available on this volume: %q, %q", shortNested, shortTemp)
	}
	if nestedAliased {
		if err := sendOne(a, "aaaaaa", filepath.Join(shortNested, "config")); !strings.Contains(err, refusedSend) {
			t.Errorf("windows 8.3 alias of nested .git (%s): %q, want it refused", shortNested, err)
		}
	}
	if tempAliased {
		if err := sendOne(a, "aaaaaa", filepath.Join(shortTemp, "config")); !strings.Contains(err, refusedSend) {
			t.Errorf("windows 8.3 alias of temp .Git (%s): %q, want it refused", shortTemp, err)
		}
		shortRoot := filepath.Join(shortTemp, "sub")
		b := newDeviceWith(t, remote, func(d *device) { d.tempDir = shortRoot })
		b.session("bbbbbb", "")
		if err := sendOne(b, "bbbbbb", filepath.Join(shortRoot, "sample.txt")); !strings.Contains(err, refusedSend) {
			t.Errorf("temp root via 8.3 alias of .Git (%s): %q, want it refused", shortRoot, err)
		}
	}
}
