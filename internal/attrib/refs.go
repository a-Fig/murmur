package attrib

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
)

// The refs, read from their files. A `git for-each-ref` started for them opens the same files one
// after another: in a Windows clone with 1,937 loose refs in 535 folders, most of them T3 Code's
// checkpoints, it took 290 ms before every tool call that could commit, and reading them here, 8
// at a time, takes 45 (2026-12-22, #1652).
//
// Only what git would read the same way is read here. For anything else, such as a file that holds
// no ref, ok is false and the caller asks git.

// perWorktree is the refs each worktree has its own of, kept in its own git directory. git lists
// the current worktree's only.
var perWorktree = []string{"refs/bisect", "refs/rewritten", "refs/worktree"}

// readBranch reads the object ID that the ref HEAD names is at, "" if the ref doesn't exist. ok is
// false for a symbolic ref too: git names the branch at the end of the chain.
func readBranch(commonDir, name string) (id string, ok bool) {
	if strings.Contains(name, "..") || strings.ContainsAny(name, `\:`) {
		return "", false // not a ref's name, and not a path to open
	}
	for _, own := range perWorktree {
		if strings.HasPrefix(name, own+"/") {
			return "", false
		}
	}
	path := filepath.Join(commonDir, filepath.FromSlash(name))
	fi, err := os.Lstat(path)
	switch {
	case err == nil && fi.Mode().IsRegular():
		id, symref, err := readRef(path)
		if err == nil {
			return id, symref == ""
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", false
		}
	case err == nil && fi.IsDir(): // other branches are named under this one's name, or were
	case !errors.Is(err, fs.ErrNotExist):
		return "", false // a link, a pipe, or unreadable
	}
	ok = packedRefs(commonDir, func(ref []byte, at string) {
		if string(ref) == name {
			id = at
		}
	})
	return id, ok
}

// readTips returns the object ID every ref is at, in any order and with repeats: what for-each-ref
// lists. A symbolic ref adds nothing, since the ref it names is listed itself.
//
// The loose files are read before packed-refs. `git pack-refs` writes a ref there before it
// deletes the ref's file, so a ref packed meanwhile is found in one or the other.
func readTips(ctx context.Context, gitDir, commonDir string) (ids []string, ok bool) {
	type dir struct{ path, name string }
	level := []dir{{filepath.Join(commonDir, "refs"), "refs"}}
	linked := gitDir != commonDir
	if linked {
		for _, name := range perWorktree {
			level = append(level, dir{filepath.Join(gitDir, filepath.FromSlash(name)), name})
		}
	}
	var files []dir
	var bad atomic.Bool
	for depth := 0; len(level) > 0; depth++ {
		found := make([][]fs.DirEntry, len(level))
		inParallel(len(level), func(i int) {
			entries, err := os.ReadDir(level[i].path)
			if err != nil && (depth == 0 && i == 0 || !errors.Is(err, fs.ErrNotExist)) {
				bad.Store(true)
			}
			found[i] = entries
		})
		if bad.Load() || ctx.Err() != nil {
			return nil, false
		}
		var next []dir
		for i, entries := range found {
			for _, e := range entries {
				// git skips these: a ref being written, and what can't be a ref's name.
				if strings.HasPrefix(e.Name(), ".") || strings.HasSuffix(e.Name(), ".lock") {
					continue
				}
				d := dir{filepath.Join(level[i].path, e.Name()), level[i].name + "/" + e.Name()}
				switch {
				case e.IsDir():
					if linked && depth == 0 && i == 0 && isPerWorktree(d.name) {
						continue // the main worktree's
					}
					next = append(next, d)
				case e.Type().IsRegular():
					files = append(files, d)
				default:
					return nil, false // a link: git follows it
				}
			}
		}
		level = next
	}

	at := make([]string, len(files))
	inParallel(len(files), func(i int) {
		if bad.Load() || ctx.Err() != nil {
			return
		}
		id, symref, err := readRef(files[i].path)
		switch {
		case errors.Is(err, fs.ErrNotExist): // deleted, or packed, since the folder was read
		case err != nil || symref != "" && !strings.HasPrefix(symref, "refs/"):
			bad.Store(true)
		default:
			at[i] = id
		}
	})
	if bad.Load() || ctx.Err() != nil {
		return nil, false
	}
	loose := make(map[string]bool, len(files))
	for i, id := range at {
		loose[files[i].name] = id != "" // a file that has gone, or is symbolic, hides no packed ref
		if id != "" {
			ids = append(ids, id)
		}
	}
	ok = packedRefs(commonDir, func(name []byte, id string) {
		if !loose[string(name)] {
			ids = append(ids, id)
		}
	})
	return ids, ok
}

func isPerWorktree(name string) bool {
	for _, own := range perWorktree {
		if name == own {
			return true
		}
	}
	return false
}

// errNoRef is a file among the refs that holds none.
var errNoRef = errors.New("not a ref")

// readRef reads a loose ref: the object ID it is at, or the ref a symbolic one names.
func readRef(path string) (id, symref string, err error) {
	f, err := openShared(path)
	if err != nil {
		return "", "", err
	}
	defer f.Close()
	var buf [1024]byte
	n, err := io.ReadFull(f, buf[:])
	if err != io.EOF && err != io.ErrUnexpectedEOF {
		if err == nil {
			err = errNoRef // too long
		}
		return "", "", err
	}
	text := strings.TrimSpace(string(buf[:n]))
	if target, found := strings.CutPrefix(text, "ref:"); found {
		return "", strings.TrimSpace(target), nil
	}
	if !objectID(text) || strings.Trim(text, "0") == "" {
		return "", "", errNoRef
	}
	return text, "", nil
}

// packedRefs calls each with every ref in packed-refs; name is only good until each returns. A line
// is "<object ID> <ref>"; the others are the header and, after an annotated tag, "^" and the commit
// it peels to. The file is closed before it is parsed, so git waits less to replace it.
func packedRefs(commonDir string, each func(name []byte, id string)) bool {
	b, err := readShared(filepath.Join(commonDir, "packed-refs"))
	if err != nil {
		return errors.Is(err, fs.ErrNotExist)
	}
	for line := range bytes.Lines(b) {
		line = bytes.TrimRight(line, "\r\n")
		if len(line) == 0 || line[0] == '#' || line[0] == '^' {
			continue
		}
		at, name, found := bytes.Cut(line, []byte(" "))
		id := string(at)
		if !found || !objectID(id) {
			return false
		}
		each(name, id)
	}
	return true
}

// readShared is os.ReadFile through openShared.
func readShared(path string) ([]byte, error) {
	f, err := openShared(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}

// fileReaders is how many files or folders are read at once. In a Windows clone with 159 worktrees
// (2026-11-12) 8 at once took their HEAD files from 22 ms to 5 (#507), and more were no faster; in
// one with 1,937 loose refs (2026-12-22) 8 took 48 ms, 4 took 55 and 16 took 42.
const fileReaders = 8

// inParallel calls do with 0 to n-1, up to fileReaders at once, and returns when all have.
func inParallel(n int, do func(i int)) {
	var next atomic.Int64
	var wg sync.WaitGroup
	for range min(fileReaders, n) {
		wg.Go(func() {
			for i := int(next.Add(1)) - 1; i < n; i = int(next.Add(1)) - 1 {
				do(i)
			}
		})
	}
	wg.Wait()
}
