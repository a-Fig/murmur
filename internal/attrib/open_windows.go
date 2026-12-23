package attrib

import (
	"os"

	"golang.org/x/sys/windows"
)

// openShared opens a file of git's to read, letting git delete it meanwhile, and git 2.48 or newer
// replace it. os.Open doesn't, and a git command in another worktree could then fail to update a
// ref or switch branches. An older git retries for about 70 ms, so a file isn't kept open for long.
func openShared(path string) (*os.File, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(h), path), nil
}
