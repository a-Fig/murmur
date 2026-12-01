//go:build !windows

package collaborators

import "os/exec"

func hideWindow(*exec.Cmd) {}
