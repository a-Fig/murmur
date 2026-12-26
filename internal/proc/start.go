package proc

import (
	"errors"
	"fmt"
	"os/exec"
	"time"
)

// ErrStartHung is what StartWithin's error wraps when the command's start didn't come back in
// time.
var ErrStartHung = errors.New("the command didn't start in time")

// StartWithin starts cmd, and gives up if Start hasn't returned within d.
//
// Start can hang: on GitHub's macOS runners a forked child was seen never to reach exec (#217), and
// Start waits for that with nothing to cancel it, which would stop a daemon's loop for good.
//
// On giving up, abandon is called, and must end cmd's context. A start that comes back later is
// then stopped by exec as for any context that has ended, and waited for here, so it doesn't stay a
// zombie. But the command can do what it was started to do before that, late, after the caller has
// moved on. Only a command whose late run the caller can live with belongs here.
func StartWithin(cmd *exec.Cmd, d time.Duration, abandon func()) error {
	t := time.NewTimer(d)
	defer t.Stop()
	if err := startWithin(cmd, t.C, abandon, (*exec.Cmd).Start, nil); err != nil {
		if errors.Is(err, ErrStartHung) {
			return fmt.Errorf("%w (%s)", err, d)
		}
		return err
	}
	return nil
}

// startWithin is StartWithin, giving up when giveUp fires, with start in place of cmd.Start and
// reaped, if set, told how a start that came back late ended.
func startWithin(cmd *exec.Cmd, giveUp <-chan time.Time, abandon func(), start func(*exec.Cmd) error, reaped func(error)) error {
	done := make(chan error, 1)
	go func() { done <- start(cmd) }()
	select {
	case err := <-done:
		return err
	case <-giveUp:
	}
	abandon()
	go func() {
		err := <-done
		if err == nil {
			err = cmd.Wait()
		}
		if reaped != nil {
			reaped(err)
		}
	}()
	return ErrStartHung
}
