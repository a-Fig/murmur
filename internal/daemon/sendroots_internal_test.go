package daemon

import (
	"errors"
	"io"
	"log"
	"os"
	"path/filepath"
	"testing"
)

// While the clone's git directory can't be opened, a send reads nothing, though the clone is in the
// temp folder, and though the directory is back before the file is opened.
func TestASendReadsNothingWithoutTheGitDirectory(t *testing.T) {
	for _, c := range []struct {
		name          string
		replaced, put bool // a file is in the directory's place; the directory is put back
	}{
		{name: "missing"},
		{name: "replaced by a file", replaced: true},
		{name: "missing, then put back", put: true},
		{name: "replaced by a file, then put back", replaced: true, put: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			temp := t.TempDir()
			clone := filepath.Join(temp, "clone")
			gitDir, moved := filepath.Join(clone, ".git"), filepath.Join(clone, "moved")
			note := filepath.Join(temp, "note.txt")
			if err := os.MkdirAll(gitDir, 0o700); err != nil {
				t.Fatal(err)
			}
			for _, path := range []string{filepath.Join(gitDir, "config"), note} {
				if err := os.WriteFile(path, []byte("made up"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			d := &Daemon{opt: Options{GitDir: gitDir, TempDir: temp}, log: log.New(io.Discard, "", 0)}

			// As it should be, the config is refused and the note read.
			s := d.openSendRoots(fileSender{})
			if f, err := s.openSend(filepath.Join(gitDir, "config")); !errors.Is(err, errOutside) {
				if err == nil {
					f.Close()
				}
				t.Errorf("a normal clone's config: %v, want %v", err, errOutside)
			}
			if f, err := s.openSend(note); err != nil {
				t.Errorf("a file in temp, with a normal clone: %v", err)
			} else {
				f.Close()
			}
			s.Close()

			if err := os.Rename(gitDir, moved); err != nil {
				t.Fatal(err)
			}
			if c.replaced {
				if err := os.WriteFile(gitDir, nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			s = d.openSendRoots(fileSender{})
			defer s.Close()
			config := filepath.Join(moved, "config")
			if files, err := d.readSendFiles(fileSender{}, []string{note}); !errors.Is(err, errNoGit) || len(files) != 0 {
				t.Errorf("the sender is told %v, with %d files read, want %v and none", err, len(files), errNoGit)
			}
			// A path send would refuse, saying to copy the file into temp, is told the same: a
			// copy in temp would be refused too (#1431).
			if _, err := d.readSendFiles(fileSender{}, []string{"note.txt"}); !errors.Is(err, errNoGit) {
				t.Errorf("a path that isn't full, with no git directory: %v, want %v", err, errNoGit)
			}
			if c.put {
				if c.replaced {
					if err := os.Remove(gitDir); err != nil {
						t.Fatal(err)
					}
				}
				if err := os.Rename(moved, gitDir); err != nil {
					t.Fatal(err)
				}
				config = filepath.Join(gitDir, "config")
			}
			for what, path := range map[string]string{"the config": config, "a file in temp": note} {
				f, err := s.openSend(path)
				if err == nil {
					f.Close()
					t.Errorf("%s was opened", what)
				} else if !errors.Is(err, errOutside) {
					t.Errorf("%s: %v, want %v", what, err, errOutside)
				}
			}
		})
	}
}
