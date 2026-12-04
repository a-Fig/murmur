//go:build windows

package daemon

import (
	"os"
	"syscall"

	"golang.org/x/sys/windows"
)

// fileNameNormalized requests a normalized DOS path from GetFinalPathNameByHandle
// (FILE_NAME_NORMALIZED | VOLUME_NAME_DOS == 0 in Win32 fileapi.h).
const fileNameNormalized = 0

// filePathHasGitComponent checks the opened file's normalized Windows path so 8.3 aliases of a
// .git folder or file (such as GIT~1) cannot bypass the component name check.
func filePathHasGitComponent(f *os.File) bool {
	h := windows.Handle(f.Fd())
	buf := make([]uint16, 256)
	for {
		n, err := windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), fileNameNormalized)
		if err != nil || n == 0 {
			return false
		}
		if int(n) < len(buf) {
			return hasGitComponent(syscall.UTF16ToString(buf[:n]))
		}
		buf = make([]uint16, n)
	}
}

// rootPathHasGitComponent checks an already-opened directory handle's normalized Windows path
// without re-walking the path string.
func rootPathHasGitComponent(r *os.Root) bool {
	if r == nil {
		return false
	}
	f, err := r.Open(".")
	if err != nil {
		return false
	}
	defer f.Close()
	return filePathHasGitComponent(f)
}
