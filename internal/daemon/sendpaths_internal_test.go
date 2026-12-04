package daemon

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// A reparse point that leads nowhere, as a OneDrive file not yet downloaded is, is the file or
// folder it stands for; a link or a junction, which leads somewhere, is a link.
func TestLinkIn(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "f")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(file)
	if err != nil {
		t.Fatal(err)
	}
	if linkIn(info, func() error { return nil }) || !plainFile(info) {
		t.Errorf("a plain file: link %v, plain %v", linkIn(info, func() error { return nil }), plainFile(info))
	}
	irregular := fakeInfo{info, os.ModeIrregular}
	fails := func() error { return os.ErrInvalid }
	reads := func() error { return nil }
	if runtime.GOOS == "windows" {
		if linkIn(irregular, fails) || !plainFile(irregular) {
			t.Error("a reparse point that leads nowhere isn't taken for the file it holds")
		}
		if !linkIn(irregular, reads) {
			t.Error("a junction isn't taken for a link")
		}
		if dirIrregular := (fakeInfo{info, os.ModeIrregular | os.ModeDir}); plainFile(dirIrregular) {
			t.Error("a folder that is a reparse point is taken for a file")
		}
	} else if linkIn(irregular, reads) || plainFile(irregular) {
		t.Error("off Windows an irregular entry is neither a link nor a file")
	}
}

// fakeInfo is info with mode in place of its own.
type fakeInfo struct {
	os.FileInfo
	mode os.FileMode
}

func (f fakeInfo) Mode() os.FileMode { return f.mode }
func (f fakeInfo) IsDir() bool       { return f.mode.IsDir() }

func TestIsGitDirRootAndHasGitComponent(t *testing.T) {
	for _, path := range []string{
		"/repo/.git/config",
		`C:\repo\.GIT\HEAD`,
		`\\?\C:\temp\.Git\secret`,
	} {
		if !hasGitComponent(path) {
			t.Errorf("hasGitComponent(%q) = false, want true", path)
		}
	}
	for _, path := range []string{
		"/repo/.github/workflows/ci.yml",
		"/repo/my.git/notes.txt",
		`C:\temp\plain.txt`,
	} {
		if hasGitComponent(path) {
			t.Errorf("hasGitComponent(%q) = true, want false", path)
		}
	}

	openCheck := func(dir string) bool {
		t.Helper()
		r, err := os.OpenRoot(dir)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		return isGitDirRoot(r)
	}

	plain := t.TempDir()
	if openCheck(plain) {
		t.Fatal("empty dir matched isGitDirRoot")
	}

	onlyHead := t.TempDir()
	if err := os.WriteFile(filepath.Join(onlyHead, "HEAD"), []byte("ref: refs/heads/main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if openCheck(onlyHead) {
		t.Fatal("dir with only HEAD matched isGitDirRoot")
	}

	withObjects := t.TempDir()
	if err := os.WriteFile(filepath.Join(withObjects, "HEAD"), []byte("ref: refs/heads/main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(withObjects, "objects"), 0o700); err != nil {
		t.Fatal(err)
	}
	if !openCheck(withObjects) {
		t.Fatal("dir with HEAD + objects/ did not match isGitDirRoot")
	}

	withCommondir := t.TempDir()
	if err := os.WriteFile(filepath.Join(withCommondir, "HEAD"), []byte("ref: refs/heads/main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(withCommondir, "commondir"), []byte("../..\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !openCheck(withCommondir) {
		t.Fatal("dir with HEAD + commondir did not match isGitDirRoot")
	}
}
