package collaborators

import (
	"context"
	"slices"
	"testing"
)

// The daemon that lists collaborators runs detached: gh mustn't wait on a prompt nobody answers,
// nor Output on a pipe a .cmd shim's child holds open once gh is done (#1564).
func TestGhCommandRunsUnattended(t *testing.T) {
	cmd := ghCommand(context.Background(), "github.com/a/b")
	for _, v := range []string{"GH_PROMPT_DISABLED=1", "GH_NO_UPDATE_NOTIFIER=1"} {
		if !slices.Contains(cmd.Env, v) {
			t.Errorf("gh runs without %s", v)
		}
	}
	if cmd.WaitDelay <= 0 {
		t.Error("no WaitDelay, so a held pipe keeps Output waiting")
	}
}
