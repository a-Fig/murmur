package collaborators

import (
	"context"
	"testing"
)

// The daemon that lists collaborators has no console, so a gh started plainly gets a window.
func TestGhCommandHidesItsWindow(t *testing.T) {
	cmd := ghCommand(context.Background(), "github.com/a/b")
	if cmd.SysProcAttr == nil || !cmd.SysProcAttr.HideWindow || cmd.SysProcAttr.CreationFlags&createNoWindow == 0 {
		t.Fatalf("gh would open a console window: SysProcAttr = %+v", cmd.SysProcAttr)
	}
}
