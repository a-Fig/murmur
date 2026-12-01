package proc

import (
	"errors"
	"io/fs"
	"math"

	"golang.org/x/sys/unix"
)

// exeOf is the path of the program pid runs, from the kernel's copy of the process's arguments:
// a count of them in the first four bytes, then the path the program was started from, ended by a
// zero byte. The kernel gives it only for the user's own processes.
func exeOf(pid int) (string, error) {
	if pid > math.MaxInt32 {
		return "", ErrGone
	}
	b, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil {
		// The kernel says EINVAL, not ESRCH, of an ID no process has (seen on GitHub's macOS
		// runners, 2026-11-11), and of other things too, so the process is asked for by a signal
		// that does nothing.
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, unix.ESRCH) ||
			(errors.Is(err, unix.EINVAL) && errors.Is(unix.Kill(pid, 0), unix.ESRCH)) {
			return "", ErrGone
		}
		return "", err
	}
	return parseDarwinProcArgs2(b)
}
