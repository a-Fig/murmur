package daemon

import (
	"os"
	"path/filepath"
	"testing"
)

// What local lets through and OpenRoot can't open is refused. open checked another err than the one
// OpenRoot set on Windows, so it used the nil root, and the daemon crashed (#1361). A file stands in
// for a folder that changed after local looked at it. A folder that stays as it is won't do: its
// look asks for the same access as OpenRoot, so local refuses one whose access or sharing is denied.
func TestAFolderThatCannotBeOpenedIsRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	s := &sendRoots{vols: map[string]*os.Root{}}
	defer s.Close()
	real, err := s.local(path)
	if err != nil {
		t.Fatalf("local refused it first, so this tests nothing: %v", err)
	}
	vol, rel, err := s.volume(real)
	if err != nil {
		t.Fatal(err)
	}
	r, err := vol.OpenRoot(rel)
	if err == nil {
		r.Close()
		t.Fatal("OpenRoot opened it, so this tests nothing")
	}
	t.Logf("OpenRoot: %v", err)
	if root, ok := s.open(path); ok {
		root.r.Close()
		t.Error("open took it")
	}
}
