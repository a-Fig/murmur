package gitx

import (
	"context"
	"io"
	"os"
	"os/exec"
	"time"
)

// treeGone is how long RunTree waits, after ending a command's processes, for them to be gone.
const treeGone = 10 * time.Second

// RunTree runs git as Run does, but in a process tree of its own, and when ctx ends, or git exits
// first, it ends every process in that tree and waits for them to be gone before it returns (#726).
// Run ends only git itself, which leaves a fetch's children running, and whoever cleans up after it
// can find their files still open, or written to after. On Windows the tree is a job object;
// elsewhere, a process group. It returns git's stdout, and an *Error whose Err is
// context.Cause(ctx) if ctx ended first.
//
// It is for a command that is to be stopped partway, the files fetch, so it has neither Run's retry
// of a start that hangs nor its interrupt.
func (g Git) RunTree(ctx context.Context, args ...string) (string, error) {
	args = append(g.dirArgs(), args...)
	cmd := exec.Command("git", args...)
	cmd.Env = append(append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GCM_INTERACTIVE=never"), g.Env...)
	hideWindow(cmd)
	// Output goes to files, not pipes: a child that outlives git holds a pipe open, and Wait would
	// wait for it before the tree could be ended. Each file goes when the last process that has it
	// open lets go: where git's children can outlive it (no job), one removed when RunTree returns
	// would still be open.
	stdout, err := outputFile()
	if err != nil {
		return "", &Error{Args: args, Err: err}
	}
	defer stdout.Close()
	stderr, err := outputFile()
	if err != nil {
		return "", &Error{Args: args, Err: err}
	}
	defer stderr.Close()
	cmd.Stdout, cmd.Stderr = stdout, stderr
	t, err := startTree(cmd)
	if err != nil {
		return "", &Error{Args: args, Err: err}
	}
	waited := make(chan error, 1)
	go func() { waited <- cmd.Wait() }()
	select {
	case err = <-waited:
		t.end() // what git left behind
	case <-ctx.Done():
		t.end()
		<-waited
		err = context.Cause(ctx)
	}
	out, errb := readBack(stdout), readBack(stderr)
	if err != nil {
		return out, &Error{Args: args, Stderr: errb, Err: err}
	}
	return out, nil
}

// readBack is what a command wrote to f.
func readBack(f *os.File) string {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return ""
	}
	b, _ := io.ReadAll(f)
	return string(b)
}
