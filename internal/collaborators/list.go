// Package collaborators lists the people who can push to a GitHub repository.
package collaborators

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"time"
)

// List uses the local GitHub CLI's credentials. GitHub must allow that account to
// list collaborators. An incomplete or empty response is an error.
func List(ctx context.Context, addr string) ([]string, error) {
	if addr == "" {
		return nil, errors.New("the repo isn't on GitHub, so its collaborators can't be listed")
	}
	if _, err := exec.LookPath("gh"); err != nil {
		return nil, errors.New("listing the collaborators needs the GitHub CLI, gh, which isn't installed")
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	b, err := ghCommand(ctx, addr).Output()
	if err != nil {
		return nil, errors.New("gh couldn't list the collaborators (is it signed in, with access to the repo?)")
	}
	var logins []string
	for _, l := range strings.Fields(string(b)) {
		logins = append(logins, strings.ToLower(l))
	}
	if len(logins) == 0 {
		return nil, errors.New("gh listed no collaborators who can push")
	}
	return logins, nil
}

// ghCommand is the gh call that lists addr's collaborators, set up as the page's gh calls are
// (web's ghJSON): the daemon runs detached, with nobody to answer a prompt or read an update notice,
// and no console, so the window is hidden on Windows. WaitDelay ends the wait for output a child of
// a gh that is a .cmd shim holds open once gh has exited or been killed; without it Output could wait
// past List's minute, as #829 did for claude.cmd (#1564).
func ghCommand(ctx context.Context, addr string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "gh", "api", "--hostname", "github.com", "--paginate", "repos/"+strings.TrimPrefix(addr, "github.com/")+"/collaborators", "--jq", ".[] | select(.permissions.push) | .login")
	cmd.Env = append(os.Environ(), "GH_PROMPT_DISABLED=1", "GH_NO_UPDATE_NOTIFIER=1", "NO_COLOR=1")
	cmd.WaitDelay = 2 * time.Second
	hideWindow(cmd)
	return cmd
}
